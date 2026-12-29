package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gitee.com/qiuxsgit/qiuxs-gate/internal/gate"
)

//go:embed web/dist
var assets embed.FS

func management(api http.Handler) http.Handler {
	dir, _ := fs.Sub(assets, "web/dist")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = fmt.Fprintln(w, version) })
	mux.Handle("/api/", api)
	mux.Handle("/mcp", api)
	mux.Handle("/", http.FileServerFS(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}
func run(ctx context.Context, managed bool) error {
	cfg, err := loadSettings()
	if err != nil {
		return err
	}
	dsn := cfg.dsn
	dsn.ReadTimeout = 8 * time.Second
	dsn.WriteTimeout = 8 * time.Second
	db, err := openDB(dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(16)
	db.SetConnMaxLifetime(3 * time.Minute)
	store := gate.Store{DB: db}
	if !managed {
		if err = store.Init(ctx); err != nil {
			return err
		}
	}
	s := gate.NewService(store)
	if err = s.Bootstrap(ctx, cfg.password); err != nil {
		return err
	}
	front, err := net.Listen("tcp", cfg.proxy)
	if err != nil {
		return err
	}
	defer func() { _ = front.Close() }()
	back, err := net.Listen("tcp", cfg.admin)
	if err != nil {
		return err
	}
	defer func() { _ = back.Close() }()
	if err = s.Start(ctx); err != nil {
		return err
	}
	s.StartTraffic(cfg.trafficURL, cfg.trafficPrefix)
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.StopTraffic(stopCtx) != nil {
			slog.Warn("访问统计停机补发或关闭失败")
		}
	}()
	proxy := http.Server{Handler: &s.Engine, ReadHeaderTimeout: 10 * time.Second}
	admin := http.Server{Handler: management(s.Handler()), ReadHeaderTimeout: 10 * time.Second}
	stopped := make(chan error, 2)
	go func() { stopped <- proxy.Serve(front) }()
	go func() { stopped <- admin.Serve(back) }()
	slog.Info("秋渡已启动", "version", version, "node", s.ID, "proxy", front.Addr(), "admin", back.Addr())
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
	if err := command(ctx, os.Args[1:]); err != nil {
		slog.Error("秋渡退出", "error", err)
		os.Exit(1)
	}
}
