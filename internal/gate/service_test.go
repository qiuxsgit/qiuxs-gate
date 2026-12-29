package gate

import (
	"context"
	"database/sql"
	"github.com/go-sql-driver/mysql"
	"os"
	"strings"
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
	for _, q := range []string{"DELETE FROM gate_traffic_hourly", "DELETE FROM gate_admin", "DELETE FROM gate_sessions", "DELETE FROM gate_nodes", "DELETE FROM gate_tokens", "DELETE FROM gate_config"} {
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

func TestDrainReservation(t *testing.T) {
	a, b := testCluster(t)
	ctx := t.Context()
	_, err := a.Save(ctx, fresh(), Admin)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Schedule(ctx, "mall", "web1", 0, Admin)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	x, err := a.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	m := x.Apps[0]
	g := Grant{Kind: "mcp", Apps: []string{m.ID}}
	m.Upstreams[0].URL = "http://other"
	m, err = a.Save(ctx, m, g)
	if err != nil {
		t.Fatal(err)
	}
	if err = b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	m.Upstreams = append(m.Upstreams, Upstream{Code: "new", URL: "http://one:80"})
	if _, err = a.Save(ctx, m, g); err == nil {
		t.Fatal("drained address became online without explicit restore")
	}
}

func TestDomainCanonicalization(t *testing.T) {
	for _, domain := range []string{"a.example..", "..", ".", "app..example", "app.test:80"} {
		m := fresh()
		m.Routes[0].Domain = domain
		if Validate(&Config{Apps: []App{m}}) == nil {
			t.Errorf("accepted %q", domain)
		}
	}
}

func TestConflictPointsToEditedRoute(t *testing.T) {
	a, _ := testCluster(t)
	ctx := t.Context()
	first, err := a.Save(ctx, fresh(), Admin)
	if err != nil {
		t.Fatal(err)
	}
	other := fresh()
	other.Code = "other"
	other.Upstreams = []Upstream{{Code: "web1", URL: "http://other"}}
	other.Routes[0].Path = "/other"
	if _, err = a.Save(ctx, other, Admin); err != nil {
		t.Fatal(err)
	}
	first.Routes = append(first.Routes, Route{Path: "/other/order", Domain: "api.test", Enabled: true})
	if _, err = a.Save(ctx, first, Admin); err == nil || !strings.Contains(err.Error(), "规则 2") {
		t.Fatalf("wrong row: %v", err)
	}
}
