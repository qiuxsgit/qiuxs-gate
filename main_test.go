package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitee.com/qiuxsgit/qiuxs-gate/internal/gate"
)

func TestEmbedded(t *testing.T) {
	h := management(http.NotFoundHandler())
	for _, path := range []string{"/", "/api/state", "/mcp"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if path == "/" {
			if w.Code != 200 || !strings.Contains(w.Body.String(), "秋渡") {
				t.Fatal("admin not embedded")
			}
		} else if w.Code != 404 {
			t.Fatalf("%s %d", path, w.Code)
		}
	}
}

func TestTrafficSettings(t *testing.T) {
	file := filepath.Join(t.TempDir(), ".env")
	t.Setenv("ENV_FILE", file)
	t.Setenv("GATE_TRAFFIC_REDIS_URL", "redis://inherited")
	t.Setenv("GATE_TRAFFIC_PREFIX", "inherited")
	read := func(extra string) settings {
		t.Helper()
		if err := os.WriteFile(file, []byte("DB_HOST=db\nDB_USER=gate\n"+extra), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadSettings()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := read("")
	if cfg.trafficURL != "" || cfg.trafficPrefix != "" {
		t.Fatal("inherited traffic settings")
	}
	cfg = read("GATE_TRAFFIC_REDIS_URL=redis://user:private@localhost:bad\nGATE_TRAFFIC_PREFIX=test")
	if cfg.trafficURL != "redis://user:private@localhost:bad" || cfg.trafficPrefix != "test" {
		t.Fatal("missing file settings")
	}
	var log bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	s := gate.NewService(gate.Store{})
	s.StartTraffic(cfg.trafficURL, cfg.trafficPrefix)
	if !s.Engine.Report().Traffic.Failed || bytes.Contains(log.Bytes(), []byte("private")) {
		t.Fatal("invalid URL not flagged or leaked")
	}
}
