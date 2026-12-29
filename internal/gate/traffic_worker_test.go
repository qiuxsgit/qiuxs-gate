package gate

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestTrafficWorkerHealth(t *testing.T) {
	s := NewService(Store{})
	s.StartTraffic("", "")
	a := App{ID: "a", Upstreams: []Upstream{{ID: "u"}, {ID: "v", Drain: 1, Op: 1}}}
	s.Engine.Apply(Config{Version: 1, Apps: []App{a}})
	n := Node{Fresh: true, Report: s.Engine.Report()}
	if n.Traffic.Enabled || n.Traffic.Failed || s.Engine.traffic != nil {
		t.Fatal("disabled")
	}
	before := aggregate([]Node{n}, a.Upstreams[1])
	s.StartTraffic("redis://localhost", " ")
	n.Report = s.Engine.Report()
	if !n.Traffic.Enabled || !n.Traffic.Failed || s.Engine.traffic != nil {
		t.Fatal("missing prefix")
	}
	after := aggregate([]Node{n}, a.Upstreams[1])
	if before.State != after.State || before.Complete != after.Complete {
		t.Fatal("统计影响排空")
	}
	if attempt := s.Engine.selectUp(a, ""); attempt == nil || attempt.up.ID != "u" {
		t.Fatal("统计影响选路")
	}
}

func TestTrafficWorker(t *testing.T) {
	r := testTrafficRedis(t)
	s, _ := testCluster(t)
	s.StartTraffic(os.Getenv("GATE_TEST_REDIS_URL"), r.prefix)
	w := s.Engine.worker
	w.cancel()
	w.wg.Wait()
	ctx := t.Context()
	now := time.Now()
	app := App{ID: "app"}
	record := func() { s.Engine.traffic.record(now, app, "/") }
	record()
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if w.flush(expired) == nil || !s.Engine.Report().Traffic.Failed {
		t.Fatal("Redis failure")
	}
	record()
	if w.flush(ctx) != nil || s.Engine.Report().Traffic.Failed {
		t.Fatal("Redis retry")
	}
	s.store.SetMaxOpenConns(1)
	conn, err := s.store.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	timeout, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	err = w.persist(timeout)
	_ = conn.Close()
	if err == nil || timeout.Err() != context.DeadlineExceeded || w.flush(ctx) != nil || !s.Engine.Report().Traffic.Failed {
		t.Fatal("MySQL timeout masked")
	}
	b := trafficBucket{now.Truncate(time.Hour).Unix(), app.ID}
	// Simulate the lease expiring after the timeout.
	if err := r.client.Del(ctx, r.bucketKey(b)+":lease").Err(); err != nil {
		t.Fatal(err)
	}
	if err := w.persist(ctx); err != nil || s.Engine.Report().Traffic.Failed {
		t.Fatal("persist retry", err)
	}
	var hits int
	if err := s.store.QueryRowContext(ctx, "SELECT SUM(hits) FROM gate_traffic_hourly").Scan(&hits); err != nil || hits != 2 {
		t.Fatal(hits, err)
	}
	record()
	if err := s.StopTraffic(ctx); err != nil {
		t.Fatal(err)
	}
	batch, _, err := r.snapshot(ctx, b)
	if err != nil || batch[trafficKey{Hour: b.Hour, AppID: b.AppID, Kind: "other"}].Count != 3 {
		t.Fatal("shutdown flush", err)
	}
	if w.redis.client.Ping(ctx).Err() == nil {
		t.Fatal("client left open")
	}
}

func TestTrafficWorkerInvalidPoolLimits(t *testing.T) {
	for _, query := range []string{"max_active_conns=2147483648", "max_idle_conns=2147483648", "max_active_conns=-1", "max_idle_conns=-1"} {
		t.Run(query, func(t *testing.T) {
			s := NewService(Store{})
			s.StartTraffic("redis://localhost/0?"+query, "gatetest")
			health := s.Engine.Report().Traffic
			if !health.Enabled || !health.Failed || s.Engine.traffic != nil {
				t.Fatal("invalid Redis pool limit did not disable collection")
			}
		})
	}
}
