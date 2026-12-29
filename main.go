package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gitee.com/qiuxsgit/qiuxs-gate/internal/gate"
	"github.com/go-sql-driver/mysql"
)

//go:embed web/dist
var assets embed.FS

func management(api http.Handler) http.Handler {
	dir, _ := fs.Sub(assets, "web/dist")
	mux := http.NewServeMux()
	mux.Handle("/api/", api)
	mux.Handle("/mcp", api)
	mux.Handle("/", http.FileServerFS(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
func addr(key, otherwise string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return otherwise
}
func run(ctx context.Context) error {
	dsn, err := mysql.ParseDSN(os.Getenv("GATE_DSN"))
	if err != nil || dsn.DBName == "" {
		return errors.New("请设置包含数据库名的 GATE_DSN")
	}
	dsn.Timeout = 4 * time.Second
	dsn.ReadTimeout = 8 * time.Second
	dsn.WriteTimeout = 8 * time.Second
	db, err := sql.Open("mysql", dsn.FormatDSN())
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(16)
	db.SetConnMaxLifetime(3 * time.Minute)
	store := gate.Store{DB: db}
	if err = store.Init(ctx); err != nil {
		return err
	}
	s := gate.NewService(store)
	if err = s.Bootstrap(ctx, os.Getenv("GATE_ADMIN_PASSWORD")); err != nil {
		return err
	}
	front, err := net.Listen("tcp", addr("GATE_PROXY_ADDR", "127.0.0.1:8080"))
	if err != nil {
		return err
	}
	defer func() { _ = front.Close() }()
	back, err := net.Listen("tcp", addr("GATE_ADMIN_ADDR", "127.0.0.1:9090"))
	if err != nil {
		return err
	}
	defer func() { _ = back.Close() }()
	if err = s.Start(ctx); err != nil {
		return err
	}
	proxy := http.Server{Handler: &s.Engine, ReadHeaderTimeout: 10 * time.Second}
	admin := http.Server{Handler: management(s.Handler()), ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan error, 2)
	go func() { stopped <- proxy.Serve(front) }()
	go func() { stopped <- admin.Serve(back) }()
	slog.Info("秋渡已启动", "node", s.ID, "proxy", front.Addr(), "admin", back.Addr())
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	// Keep reporting until the last proxy request (including upgraded sockets) exits.
	var done chan error
	quit := ctx.Done()
	for {
		select {
		case <-quit:
			quit = nil
			done = make(chan error, 1)
			go func() { _ = admin.Shutdown(context.Background()); done <- proxy.Shutdown(context.Background()) }()
		case err := <-stopped:
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
		case err := <-done:
			if err != nil {
				return err
			}
			done = nil
		case <-tick.C:
			if err = s.Sync(context.Background()); err != nil {
				if errors.Is(err, gate.ErrRemoved) {
					return err
				}
				slog.Warn("配置同步失败，保留当前路由")
			}
			if quit == nil && done == nil {
				active := 0
				for _, c := range s.Engine.Report().Counts {
					active += c.HTTP + c.WS + c.SSE
				}
				if active == 0 {
					return s.Leave(context.Background())
				}
			}
		}
	}
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("秋渡退出", "error", err)
		os.Exit(1)
	}
}
