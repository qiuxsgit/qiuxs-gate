package gate

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func trafficApp() App {
	return App{ID: "a", Code: "mall", Revision: 2, TrafficRules: []TrafficRule{{ID: "r", Name: "用户", Mode: "prefix", Path: "/api", Enabled: true}}}
}

func TestTrafficCounter(t *testing.T) {
	at := time.Date(2026, 12, 29, 10, 59, 59, 0, time.FixedZone("CST", 8*3600))
	now := at.Add(time.Second)
	hour := at.Add(-59*time.Minute - 59*time.Second).Unix()
	a := trafficApp()
	c := newTrafficCounter()
	key := trafficKey{hour, "a", "r", "path", "/api/1"}
	c.record(at, a, key.Path)
	first := c.pending(now)
	if first[key] != (trafficValue{1, "mall", "用户", 2}) {
		t.Fatal(first)
	}
	c.record(now, a, key.Path)
	c.record(at, a, key.Path)
	c.ack(first)
	next := key
	next.Hour += 3600
	batch := c.pending(now)
	if batch[key].Count != 2 || batch[next].Count != 1 {
		t.Fatal(batch)
	}
	c.ack(batch)
	if len(c.pending(now)) != 0 {
		t.Fatal("ack")
	}
	var wg sync.WaitGroup
	for range 100 {
		wg.Go(func() { c.record(at, a, key.Path) })
	}
	wg.Wait()
	c.record(at, a, "/api/2")
	c.record(at, App{ID: "b"}, "/private")
	c.record(at, a, "/outside")
	batch = c.pending(now)
	if len(batch) != 4 || batch[key].Count != 102 || batch[trafficKey{hour, "a", "r", "path", "/api/2"}].Count != 1 {
		t.Fatal(batch)
	}
	for _, id := range []string{"a", "b"} {
		if batch[trafficKey{Hour: hour, AppID: id, Kind: "other"}].Count != 1 {
			t.Fatal(batch)
		}
	}
	if len(c.pending(now.Add(time.Hour))) != 0 {
		t.Fatal("expired hour")
	}
}

func TestTrafficCounterLimits(t *testing.T) {
	c := newTrafficCounter()
	at := time.Unix(3600, 0)
	a := trafficApp()
	path := "/api/" + strings.Repeat("x", 1019)
	c.record(at, a, path)
	c.record(at, a, path+"x")
	for i := range 10000 {
		c.record(at, a, "/api/"+strconv.Itoa(i))
	}
	c.record(at, a, path)
	b := a
	b.ID = "b"
	c.record(at, b, path)
	batch := c.pending(at)
	if len(batch) != 10002 || batch[trafficKey{3600, "a", "r", "path", path}].Count != 2 ||
		batch[trafficKey{3600, "a", "r", "overflow", ""}].Count != 2 ||
		batch[trafficKey{3600, "b", "r", "path", path}].Count != 1 {
		t.Fatal("unexpected path limits", len(batch))
	}
}

func BenchmarkTrafficRecord(b *testing.B) {
	a := trafficApp()
	at := time.Now()
	for _, mode := range []string{"disabled", "hot", "changing"} {
		b.Run(mode, func(b *testing.B) {
			var c *trafficCounter
			if mode != "disabled" {
				c = newTrafficCounter()
			}
			path := "/api/1"
			i := 0
			for b.Loop() {
				if c != nil {
					if mode == "changing" {
						path = "/api/" + strconv.Itoa(i)
						i++
					}
					c.record(at, a, path)
				}
			}
		})
	}
}
