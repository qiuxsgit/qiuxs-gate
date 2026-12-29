package gate

import (
	"context"
	"database/sql"
	"errors"
	"github.com/go-sql-driver/mysql"
	"maps"
	"slices"
	"strings"
)

// saveTraffic writes one application-hour snapshot atomically.
func (s Store) saveTraffic(ctx context.Context, batch trafficBatch) error {
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for chunk := range slices.Chunk(slices.Collect(maps.Keys(batch)), 500) {
		args := make([]any, 0, 9*len(chunk))
		for _, k := range chunk {
			v := batch[k]
			args = append(args, k.Hour, k.AppID, k.RuleID, k.Kind, k.Path, v.Code, v.Name, v.Revision, v.Count)
		}
		values := strings.TrimSuffix(strings.Repeat("(?,?,?,?,?,?,?,?,?),", len(chunk)), ",")
		_, err := tx.ExecContext(ctx, `INSERT INTO gate_traffic_hourly
			(hour_start,app_id,rule_id,kind,path,app_code,rule_name,revision,hits)
			VALUES `+values+` ON DUPLICATE KEY UPDATE
				app_code=IF(VALUES(revision)>revision,VALUES(app_code),app_code),
				rule_name=IF(VALUES(revision)>revision,VALUES(rule_name),rule_name),
				revision=GREATEST(revision,VALUES(revision)),
				hits=GREATEST(hits,VALUES(hits))`, args...)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

type trafficQuery struct {
	From, To              int64
	AppID, RuleID, Search string
	Page, Size            int
}
type trafficPoint struct {
	Hour  int64
	Count string
}
type trafficRow struct{ ID, Name, Kind, Count string }
type trafficResult struct {
	Total, ParentTotal, Overflow string
	Trend                        []trafficPoint
	Rows                         []trafficRow
	AppCode, RuleName            string
	Matched                      int
	WrittenAt                    *int64
	Health                       string
	HasRules                     bool
}

func trafficHealth(ns []Node) string {
	if len(ns) == 0 {
		return "incomplete"
	}
	for _, n := range ns {
		if !n.Fresh || n.Traffic == nil || n.Traffic.Failed || n.Traffic.Enabled != ns[0].Traffic.Enabled {
			return "incomplete"
		}
	}
	if ns[0].Traffic.Enabled {
		return "ok"
	}
	return "disabled"
}

// Prefix each snapshot with its fixed-width revision so MAX selects the latest label.
const latestCode = "SUBSTRING(MAX(CONCAT(LPAD(revision,20,'0'),app_code)),21)"
const latestName = "SUBSTRING(MAX(CONCAT(LPAD(revision,20,'0'),rule_name)),21)"

func (s Store) traffic(ctx context.Context, q trafficQuery) (trafficResult, error) {
	out := trafficResult{Total: "0", ParentTotal: "0", Overflow: "0", Rows: []trafficRow{}, Trend: []trafficPoint{}}
	tx, err := s.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	ns, err := nodes(ctx, tx)
	if err != nil {
		return out, err
	}
	out.Health = trafficHealth(ns)
	if q.AppID != "" {
		config, err := load(ctx, tx, false)
		if err != nil {
			return out, err
		}
		for _, a := range config.Apps {
			if a.ID == q.AppID {
				out.AppCode, out.HasRules = a.Code, len(a.TrafficRules) > 0
				for _, r := range a.TrafficRules {
					if r.ID == q.RuleID {
						out.RuleName = r.Name
					}
				}
				break
			}
		}
	}
	err = out.query(ctx, tx, q)
	var dbErr *mysql.MySQLError
	if errors.As(err, &dbErr) && dbErr.Number == 1146 {
		// Older deployments with statistics disabled may not have the hourly table.
		if out.Health != "disabled" {
			out.Health = "incomplete"
		}
		return out, nil
	}
	return out, err
}

func (out *trafficResult) query(ctx context.Context, tx *sql.Tx, q trafficQuery) error {
	where := " FROM gate_traffic_hourly WHERE hour_start>=? AND hour_start<?"
	args := []any{q.From, q.To}
	group, columns := "app_id", "app_id,"+latestCode+",'app'"
	labels := "?, ?, 0"
	if q.AppID != "" {
		if q.RuleID == "" {
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(hits),0)"+where, args...).Scan(&out.ParentTotal); err != nil {
				return err
			}
		}
		where += " AND app_id=?"
		args = append(args, q.AppID)
		group, columns = "rule_id", "rule_id,IF(rule_id='','其他',"+latestName+"),IF(rule_id='','other','rule')"
		labels = "COALESCE(" + latestCode + ",?), ?, COALESCE(MAX(rule_id<>''),0)"
	}
	var hasRules bool
	if q.RuleID != "" {
		err := tx.QueryRowContext(ctx, "SELECT COALESCE(SUM(hits),0),"+labels+where,
			out.AppCode, out.RuleName, q.From, q.To, q.AppID).Scan(&out.ParentTotal, &out.AppCode, &out.RuleName, &hasRules)
		if err != nil {
			return err
		}
		out.HasRules = out.HasRules || hasRules
		where += " AND rule_id=?"
		args = append(args, q.RuleID)
		group, columns = "path", "'',path,'path'"
		labels = "?, COALESCE(" + latestName + ",?), 0"
	}
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(hits),0),
		COALESCE(SUM(IF(kind='overflow',hits,0)),0),FLOOR(UNIX_TIMESTAMP(MAX(written_at))),`+labels+where,
		append([]any{out.AppCode, out.RuleName}, args...)...).Scan(&out.Total, &out.Overflow, &out.WrittenAt, &out.AppCode, &out.RuleName, &hasRules)
	if err != nil {
		return err
	}
	out.HasRules = out.HasRules || hasRules
	if out.WrittenAt == nil {
		return nil
	}
	trend, err := tx.QueryContext(ctx, "SELECT hour_start,SUM(hits)"+where+" GROUP BY hour_start ORDER BY hour_start", args...)
	if err != nil {
		return err
	}
	defer func() { _ = trend.Close() }()
	for trend.Next() {
		var p trafficPoint
		if err := trend.Scan(&p.Hour, &p.Count); err != nil {
			return err
		}
		out.Trend = append(out.Trend, p)
	}
	if err := trend.Err(); err != nil {
		return err
	}
	if q.RuleID != "" {
		where += " AND kind='path'"
		if q.Search != "" {
			where += " AND LOCATE(CAST(? AS BINARY),path)>0"
			args = append(args, q.Search)
		}
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(DISTINCT "+group+")"+where, args...).Scan(&out.Matched); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+columns+",SUM(hits) AS total"+where+" GROUP BY "+group+" ORDER BY total DESC,"+group+" LIMIT ? OFFSET ?", append(args, q.Size, (q.Page-1)*q.Size)...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var row trafficRow
		if err := rows.Scan(&row.ID, &row.Name, &row.Kind, &row.Count); err != nil {
			return err
		}
		out.Rows = append(out.Rows, row)
	}
	return rows.Err()
}
