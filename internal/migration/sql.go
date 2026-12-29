// Package migration preflights the limited SQL subset used by production releases.
package migration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/go-sql-driver/mysql"
)

type Statement struct {
	text     string
	line     int
	skipCode uint16
}

// Tokenize before splitting so semicolons in quoted values and comments stay inert.
var token = regexp.MustCompile(`(?s)^(?:\s+|#[^\n]*|--(?:[\t ][^\n]*|\r?\n|$)|/\*.*?\*/|'(?:[^'\\]|\\.|'')*'|"(?:[^"\\]|\\.|"")*"|` +
	"`(?:[^`]|``)*`" + `|[0-9]+\.[0-9]+|[\pL\pN_$]+|.)`)

func Parse(source string) ([]Statement, error) {
	var plan []Statement
	var words []string
	var text strings.Builder
	line, start, depth := 1, 1, 0
	source = strings.TrimPrefix(source, "\ufeff") + "\n;"
	for source != "" {
		raw := token.FindString(source)
		if raw == "" {
			return nil, fmt.Errorf("第 %d 行 SQL 编码无效", line)
		}
		if len(words) == 0 {
			start = line
		}
		line += strings.Count(raw, "\n")
		if strings.HasPrefix(source, "/*!") || strings.HasPrefix(source, "/*+") || strings.HasPrefix(source, "/*M!") || strings.HasPrefix(source, "/*") && raw == "/" {
			return nil, fmt.Errorf("第 %d 行 SQL 注释无效", start)
		}
		source = source[len(raw):]
		if strings.TrimSpace(raw) == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(raw, "--") || strings.HasPrefix(raw, "/*") {
			text.WriteByte(' ')
			continue
		}
		if raw == ";" {
			if len(words) > 0 {
				code, ok := classify(words)
				if !ok || depth != 0 {
					return nil, fmt.Errorf("第 %d 行 SQL 不在自动发布支持范围内", start)
				}
				plan = append(plan, Statement{text: strings.TrimSpace(text.String()), line: start, skipCode: code})
			}
			text.Reset()
			words = nil
			continue
		}
		word := strings.ToUpper(raw)
		switch raw {
		case "'", "\"", "`", ".":
			return nil, fmt.Errorf("第 %d 行引号未闭合或使用了跨库限定名称", start)
		case "(":
			depth++
		case ")":
			depth--
			if depth < 0 {
				return nil, fmt.Errorf("第 %d 行括号不匹配", start)
			}
		case ",":
			if depth == 0 && len(words) > 0 && words[0] == "ALTER" {
				return nil, fmt.Errorf("第 %d 行每条 ALTER 仅允许一个操作", start)
			}
		}
		if raw[0] == '`' {
			word = "quoted_identifier"
		}
		words = append(words, word)
		text.WriteString(raw)
	}
	if len(words) != 0 {
		return nil, errors.New("SQL 语句不完整")
	}
	return plan, nil
}

// Only tolerate duplicate-column or duplicate-index errors on the matching ADD.
func classify(w []string) (uint16, bool) {
	n := len(w)
	if n < 4 {
		return 0, false
	}
	switch w[0] {
	case "CREATE":
		if w[1] == "TABLE" {
			return 0, n > 7 && strings.Join(w[2:5], " ") == "IF NOT EXISTS" && w[6] == "("
		}
		if w[1] == "UNIQUE" {
			w = w[1:]
		}
		return 1061, len(w) > 6 && w[1] == "INDEX" && w[3] == "ON" && w[5] == "("
	case "ALTER":
		if w[1] != "TABLE" || n < 6 {
			return 0, false
		}
		if w[3] == "MODIFY" {
			return 0, true
		}
		if w[3] != "ADD" {
			return 0, false
		}
		switch w[4] {
		case "INDEX", "KEY":
			return 1061, n > 7 && w[6] == "("
		case "UNIQUE", "FULLTEXT", "SPATIAL":
			return 1061, n > 8 && (w[5] == "KEY" || w[5] == "INDEX") && w[7] == "("
		case "CONSTRAINT", "PRIMARY", "FOREIGN", "CHECK", "(":
			return 0, false
		case "COLUMN":
			return 1060, n >= 7 && w[5] != "("
		default:
			return 1060, true
		}
	case "INSERT":
		return 0, w[1] == "INTO"
	case "UPDATE":
		return 0, w[2] == "SET"
	case "DELETE":
		return 0, w[1] == "FROM"
	}
	return 0, false
}

func (s Statement) duplicate(err error) bool {
	var sqlErr *mysql.MySQLError
	return s.skipCode != 0 && errors.As(err, &sqlErr) && sqlErr.Number == s.skipCode
}

func Execute(ctx context.Context, db *sql.DB, plan []Statement) error {
	conn, err := db.Conn(ctx)
	if err != nil {
		return errors.New("无法连接目标数据库")
	}
	defer func() { _ = conn.Close() }()
	var mode string
	var autocommit bool
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode, @@SESSION.autocommit").Scan(&mode, &autocommit); err != nil {
		return errors.New("无法读取 SQL 模式")
	}
	if !autocommit {
		return errors.New("MySQL 会话未开启自动提交，已取消 SQL 执行")
	}
	if strings.Contains(mode, "ANSI_QUOTES") || strings.Contains(mode, "NO_BACKSLASH_ESCAPES") {
		return errors.New("当前 MySQL 引号或转义模式不支持自动 SQL")
	}
	for i, q := range plan {
		_, err = conn.ExecContext(ctx, q.text)
		if q.duplicate(err) {
			slog.Info("跳过已存在的字段或索引", "line", q.line, "code", q.skipCode)
			continue
		}
		if err != nil {
			var code uint16
			var sqlErr *mysql.MySQLError
			if errors.As(err, &sqlErr) {
				code = sqlErr.Number
			}
			return fmt.Errorf("第 %d 条 SQL（第 %d 行）执行失败，MySQL 错误码 %d", i+1, q.line, code)
		}
	}
	slog.Info("SQL 阶段完成", "statements", len(plan))
	return nil
}
