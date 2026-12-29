package gate

import (
	"fmt"
	"testing"
)

func TestTrafficHourly(t *testing.T) {
	a, _ := testCluster(t)
	s, ctx := a.store, t.Context()
	save := func(batch trafficBatch) {
		t.Helper()
		if err := s.saveTraffic(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	k := trafficKey{3600, "app", "rule", "path", "/A"}
	save(trafficBatch{k: {Count: 3, Revision: 1, Code: "old", Name: "旧"}})
	save(trafficBatch{k: {Count: 5, Revision: 2, Code: "new", Name: "新"}})
	read := func() string {
		t.Helper()
		var code, name, written string
		var count, revision int
		if err := s.QueryRowContext(ctx, "SELECT app_code,rule_name,hits,revision,CAST(written_at AS CHAR) FROM gate_traffic_hourly").Scan(&code, &name, &count, &revision, &written); err != nil {
			t.Fatal(err)
		}
		if code != "new" || name != "新" || count != 5 || revision != 2 {
			t.Fatal(code, name, count, revision)
		}
		return written
	}
	before := read()
	save(trafficBatch{k: {Count: 5, Revision: 2, Code: "new", Name: "新"}})
	save(trafficBatch{k: {Count: 3, Revision: 1, Code: "old", Name: "旧"}})
	if before != read() {
		t.Fatal("重放刷新了写入时间")
	}
	lower, rebuilt := k, k
	lower.Path = "/a"
	rebuilt.RuleID = "rebuilt"
	batch := trafficBatch{lower: {Count: 1, Name: "新"}, rebuilt: {Count: 1, Name: "新"}}
	for i := range 500 {
		key := k
		key.Path = fmt.Sprintf("/%d", i)
		batch[key] = trafficValue{Count: 1}
	}
	save(batch)
	var rows, total int
	if err := s.QueryRowContext(ctx, "SELECT COUNT(*),SUM(hits) FROM gate_traffic_hourly").Scan(&rows, &total); err != nil || rows != 503 || total != 507 {
		t.Fatal(rows, total, err)
	}
}
