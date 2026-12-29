package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"gitee.com/qiuxsgit/qiuxs-gate/internal/migration"
	"github.com/go-sql-driver/mysql"
	"github.com/joho/godotenv"
)

var version = "dev"

type settings struct {
	trafficURL, trafficPrefix string
	dsn                       *mysql.Config
	password, proxy, admin    string
}

func loadSettings() (settings, error) {
	get := os.Getenv
	if file := os.Getenv("ENV_FILE"); file != "" {
		values, err := godotenv.Read(file)
		if err != nil {
			return settings{}, errors.New("无法读取 ENV_FILE，请检查配置文件及格式")
		}
		get = func(key string) string { return values[key] }
	}
	dsn, err := databaseConfig(get)
	if err != nil {
		return settings{}, err
	}
	dsn.Timeout = 4 * time.Second
	v := settings{dsn: dsn, password: get("GATE_ADMIN_PASSWORD"), admin: get("GATE_ADMIN_ADDR"), proxy: get("GATE_PROXY_ADDR")}
	v.trafficURL = get("GATE_TRAFFIC_REDIS_URL")
	v.trafficPrefix = get("GATE_TRAFFIC_PREFIX")
	if v.admin == "" {
		v.admin = "127.0.0.1:9090"
	}
	if v.proxy == "" {
		v.proxy = "127.0.0.1:8080"
	}
	return v, nil
}

// AEC expands shared variables before delivery. Never mix partial DB_* settings
// with the legacy DSN, especially when running production migrations.
func databaseConfig(get func(string) string) (*mysql.Config, error) {
	host, port, user, password, name := get("DB_HOST"), get("DB_PORT"), get("DB_USER"), get("DB_PASSWORD"), get("DB_NAME")
	if host == "" && port == "" && user == "" && password == "" && name == "" && get("GATE_DSN") != "" {
		old, err := mysql.ParseDSN(get("GATE_DSN"))
		if err != nil || old.DBName == "" {
			return nil, errors.New("旧版 GATE_DSN 无效")
		}
		return old, nil
	}
	if host == "" || user == "" {
		return nil, errors.New("请配置 DB_HOST 和 DB_USER")
	}
	if port == "" {
		port = "3306"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return nil, errors.New("DB_PORT 应为 1 至 65535")
	}
	if name == "" {
		name = "qiuxs_gate"
	}
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(host, strconv.Itoa(n))
	cfg.User = user
	cfg.Passwd = password
	cfg.DBName = name
	cfg.ParseTime = true
	return cfg, nil
}

func openDB(cfg *mysql.Config) (*sql.DB, error) {
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return nil, errors.New("MySQL 配置无效")
	}
	return sql.OpenDB(connector), nil
}

func listenPort(addr string) (int, error) {
	_, raw, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, errors.New("监听地址应为 host:port")
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("监听端口应为 1 至 65535")
	}
	return port, nil
}

func executeSQL(ctx context.Context, args []string) error {
	opts := flag.NewFlagSet("execute-sql", flag.ContinueOnError)
	file := opts.String("file", "", "本次发布 SQL")
	check := opts.Bool("check", false, "仅预检，不读取配置或连接数据库")
	if opts.Parse(args) != nil || *file == "" || opts.NArg() != 0 {
		return errors.New("用法：execute-sql --file <SQL> [--check]")
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	plan, err := migration.Parse(string(data))
	if err != nil {
		return err
	}
	slog.Info("SQL 预检通过", "statements", len(plan))
	if *check || len(plan) == 0 {
		return nil
	}
	cfg, err := loadSettings()
	if err != nil {
		return err
	}
	db, err := openDB(cfg.dsn)
	if err != nil {
		return errors.New("无法初始化 MySQL 连接")
	}
	defer func() { _ = db.Close() }()
	return migration.Execute(ctx, db, plan)
}

func probe(ctx context.Context, expected string) error {
	v, err := loadSettings()
	if err != nil {
		return err
	}
	host, port, err := net.SplitHostPort(v.admin)
	if err != nil {
		return errors.New("GATE_ADMIN_ADDR 格式有误")
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/healthz", nil)
	if err != nil {
		return err
	}
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("管理端尚未就绪")
	}
	defer func() { _ = res.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(res.Body, 256))
	if err != nil || res.StatusCode != http.StatusOK || strings.TrimSpace(string(data)) != expected {
		return errors.New("运行版本与发布版本不一致")
	}
	return nil
}
func command(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return run(ctx, false)
	}
	switch args[0] {
	case "serve":
		return run(ctx, true)
	case "execute-sql":
		return executeSQL(ctx, args[1:])
	case "probe":
		if len(args) == 2 {
			return probe(ctx, args[1])
		}
	case "proxy-port":
		cfg, err := loadSettings()
		if err != nil {
			return err
		}
		port, err := listenPort(cfg.proxy)
		if err != nil {
			return err
		}
		admin, err := listenPort(cfg.admin)
		if err != nil {
			return err
		}
		if admin == port {
			return errors.New("部署时管理和代理端口应分开")
		}
		fmt.Println(port)
		return nil
	case "version":
		fmt.Println(version)
		return nil
	}
	return errors.New("用法：qiuxs-gate [serve | execute-sql | probe <version> | proxy-port | version]")
}
