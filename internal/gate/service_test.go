package gate

import (
	"context"
	"database/sql"
	"github.com/go-sql-driver/mysql"
	"os"
	"sync"
	"sync/atomic"
	"testing"
)

func testCluster(t *testing.T) (*Service, *Service) {
	t.Helper()
	dsn := os.Getenv("GATE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires a disposable gatetest database")
	}
	conf, err := mysql.ParseDSN(dsn)
	if err != nil || conf.DBName != "gatetest" {
		t.Fatal("use isolated gatetest")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := Store{db}
	ctx := t.Context()
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM gate_nodes", "DELETE FROM gate_tokens", "DELETE FROM gate_config"} {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Init(ctx); err != nil {
		t.Fatal(err)
	}
	a, b := NewService(s), NewService(s)
	for _, v := range []*Service{a, b} {
		if err = v.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return a, b
}
func fresh() App {
	a := sample("http://one")
	a.ID = ""
	a.Upstreams = []Upstream{{Code: "web1", URL: "http://one"}, {Code: "web2", URL: "http://two"}}
	return a
}
func TestCluster(t *testing.T) {
	a, b := testCluster(t)
	ctx := context.Background()
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i, v := range []*Service{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := fresh()
			if i == 1 {
				m.Code = "other"
				m.Upstreams[0].URL = "http://three"
				m.Upstreams[1].URL = "http://four"
			}
			if _, err := v.Save(ctx, m, Admin); err == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal(successes.Load())
	}
	data, err := a.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	app := data.Apps[0]
	op, err := a.Schedule(ctx, app.Code, "web1", 0, Admin)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		x, err := a.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s := x.Status[app.Upstreams[0].ID]
		if s.Applied != want || s.Complete != want || (s.Total != nil) != want {
			t.Fatalf("want %t: %+v", want, s)
		}
	}
	check(false)
	if err = b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, err = a.Schedule(ctx, app.Code, "web2", 0, Admin); err == nil {
		t.Fatal("last online")
	}
	if _, err = a.Schedule(ctx, app.Code, "web1", op+1, Admin); err == nil {
		t.Fatal("stale operation")
	}
	if _, err = a.store.ExecContext(ctx, "UPDATE gate_nodes SET seen=NOW(6)-INTERVAL 10 SECOND WHERE id=?", b.ID); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err = a.Save(ctx, app, Admin); err == nil {
		t.Fatal("stale config overwrote drain")
	}
	if _, err = a.Schedule(ctx, app.Code, "web1", op, Admin); err != nil {
		t.Fatal(err)
	}
}
