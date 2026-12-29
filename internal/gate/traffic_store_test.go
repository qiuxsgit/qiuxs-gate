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

func TestTrafficQuery(t *testing.T) {
	a, b := testCluster(t)
	s, ctx := a.store, t.Context()
	q := trafficQuery{From: 3600, To: 10800, Page: 1, Size: 20}
	read := func() trafficResult {
		t.Helper()
		result, err := s.traffic(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if r := read(); r.Total != "0" || r.WrittenAt != nil || r.Health != "disabled" || r.Rows == nil || r.Trend == nil {
		t.Fatal(r)
	}
	configured := fresh()
	configured.TrafficRules = []TrafficRule{{Name: "用户", Mode: "prefix", Path: "/users", Enabled: true}}
	saved, err := a.Save(ctx, configured, Admin)
	if err != nil {
		t.Fatal(err)
	}
	q.AppID = saved.ID
	if r := read(); !r.HasRules || r.AppCode != saved.Code || r.Total != "0" {
		t.Fatal(r)
	}
	q.AppID = ""
	if err := s.saveTraffic(ctx, trafficBatch{
		{0, "a", "r", "path", "/before"}:    {Count: 50},
		{3600, "a", "r", "path", "/A%"}:     {Count: 3, Revision: 2, Code: "mall", Name: "用户"},
		{7200, "a", "r", "path", "/a_"}:     {Count: 2, Revision: 1, Code: "old", Name: "旧"},
		{7200, "a", "r", "overflow", ""}:    {Count: 1, Revision: 1, Code: "old", Name: "旧"},
		{3600, "a", "", "other", ""}:        {Count: 4, Code: "mall"},
		{10800, "a", "r", "path", "/after"}: {Count: 50, Revision: 3},
		{3600, "b", "", "other", ""}:        {Count: 10, Code: "mall"},
		{3600, "c", "", "other", ""}:        {Count: 9007199254740993, Code: "huge"},
	}); err != nil {
		t.Fatal(err)
	}
	if r := read(); r.Total != "9007199254741013" || r.Matched != 3 || r.Rows[0].Count != "9007199254740993" || r.Rows[1].ID != "a" || r.Rows[1].Name != "mall" || r.Rows[1].Kind != "app" || r.WrittenAt == nil {
		t.Fatal(r)
	}
	q.Page, q.Size = 3, 1
	if r := read(); len(r.Rows) != 1 || r.Rows[0].ID != "b" || r.Matched != 3 {
		t.Fatal(r)
	}
	q.Page, q.Size, q.AppID = 1, 20, "b"
	if r := read(); r.HasRules || r.Total != "10" {
		t.Fatal(r)
	}
	q.AppID = "a"
	if r := read(); r.Total != "10" || !r.HasRules || r.ParentTotal != "9007199254741013" || r.AppCode != "mall" || r.Rows[0].Name != "用户" || r.Rows[0].Count != "6" || r.Rows[1].Kind != "other" || r.Rows[1].Name != "其他" {
		t.Fatal(r)
	}
	q.RuleID = "r"
	if r := read(); r.Total != "6" || r.Matched != 2 || r.RuleName != "用户" || len(r.Trend) != 2 || r.Trend[0].Hour != 3600 || r.Trend[1].Count != "3" {
		t.Fatal(r)
	}
	for search, path := range map[string]string{"%": "/A%", "_": "/a_", "A": "/A%", "a": "/a_"} {
		q.Search = search
		if r := read(); r.Total != "6" || r.ParentTotal != "10" || r.Overflow != "1" || r.Matched != 1 || r.Rows[0].Name != path || r.Rows[0].Kind != "path" || r.Trend[1].Count != "3" {
			t.Fatal(r)
		}
	}
	q.Page = 2
	if r := read(); len(r.Rows) != 0 || r.Matched != 1 {
		t.Fatal(r)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.ExecContext(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE gate_nodes SET report='{"Traffic":{"Enabled":true}}',seen=NOW(6)`)
	if r := read(); r.Health != "ok" {
		t.Fatal(r)
	}
	for _, report := range []string{`{"Traffic":{"Enabled":false}}`, `{"Traffic":{"Enabled":true,"Failed":true}}`, `{}`} {
		exec("UPDATE gate_nodes SET report=? WHERE id=?", report, b.ID)
		if r := read(); r.Health != "incomplete" {
			t.Fatal(r)
		}
	}
	exec(`UPDATE gate_nodes SET report='{"Traffic":{"Enabled":true}}',seen=NOW()-INTERVAL 6 SECOND WHERE id=?`, b.ID)
	if r := read(); r.Health != "incomplete" {
		t.Fatal(r)
	}
	exec("DELETE FROM gate_nodes")
	if r := read(); r.Health != "incomplete" {
		t.Fatal(r)
	}
	exec(`INSERT INTO gate_nodes VALUES ('test',NOW(6),'{"Traffic":{"Enabled":false}}')`)
	exec("DROP TABLE gate_traffic_hourly")
	if r := read(); r.Total != "0" || r.WrittenAt != nil || r.Health != "disabled" {
		t.Fatal(r)
	}
	exec("DELETE FROM gate_nodes")
	if r := read(); r.Total != "0" || r.WrittenAt != nil || r.Health != "incomplete" {
		t.Fatal(r)
	}
	if err := s.Init(ctx); err != nil {
		t.Fatal(err)
	}
}
