package gate

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func testTrafficRedis(t *testing.T) *trafficRedis {
	t.Helper()
	url := os.Getenv("GATE_TEST_REDIS_URL")
	if url == "" {
		t.Skip("GATE_TEST_REDIS_URL 未设置")
	}
	opts, err := redis.ParseURL(url)
	if err != nil {
		t.Fatal("GATE_TEST_REDIS_URL 格式错误")
	}
	r := &trafficRedis{client: redis.NewClient(opts), prefix: "gatetest:" + rand.Text(), node: "first"}
	t.Cleanup(func() {
		ctx := context.Background()
		keys, err := r.client.Keys(ctx, r.prefix+":*").Result()
		if err != nil {
			t.Error(err)
		} else if len(keys) > 0 {
			if err := r.client.Del(ctx, keys...).Err(); err != nil {
				t.Error(err)
			}
		}
		if err := r.client.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func TestTrafficRedisReplay(t *testing.T) {
	ctx := t.Context()
	r := testTrafficRedis(t)
	b := trafficBucket{Hour: time.Now().Truncate(time.Hour).Unix(), AppID: "app"}
	key := trafficKey{Hour: b.Hour, AppID: b.AppID, RuleID: "rule", Kind: "path", Path: "/a:b|c\x00\xff"}
	push := func(k trafficKey, count uint64, revision int64, name string) {
		t.Helper()
		if err := r.push(ctx, trafficBatch{k: {Count: count, Revision: revision, Code: name, Name: name}}); err != nil {
			t.Fatal(err)
		}
	}
	read := func(bucket trafficBucket) (trafficBatch, string) {
		t.Helper()
		batch, version, err := r.snapshot(ctx, bucket)
		if err != nil {
			t.Fatal(err)
		}
		return batch, version
	}

	push(key, 3, 2, "new") // Assume the first acknowledgement was lost.
	_, first := read(b)
	push(key, 3, 2, "new")
	push(key, 2, 1, "old")
	if _, v := read(b); first == "" || v != first {
		t.Fatal(first, v)
	}
	r.node = "second"
	push(key, 2, 1, "old")
	before, v := read(b)
	if v == first || before[key] != (trafficValue{Count: 5, Revision: 2, Code: "new", Name: "new"}) {
		t.Fatal("跨节点汇总错误")
	}
	r.node = "restarted"
	push(key, 1, 1, "old")
	after, _ := read(b)
	if after[key].Count != 6 {
		t.Fatal("重启计数错误")
	}
	for _, k := range []string{r.bucketKey(b), r.pendingKey(b.Hour)} {
		expiry, err := r.client.ExpireTime(ctx, k).Result()
		if err != nil || int64(expiry/time.Second) != key.Hour+49*3600 {
			t.Fatal(expiry, err)
		}
	}
	if ok, err := r.client.SIsMember(ctx, r.pendingKey(b.Hour), b.AppID).Result(); err != nil || !ok {
		t.Fatal(ok, err)
	}

	otherPath := key
	otherPath.Path = "/a:b|c\x00\xfe"
	push(otherPath, 1<<53, 2, "new")
	push(otherPath, 1<<53+1, 2, "new")
	late := key
	late.Hour -= 3600
	push(late, 9, 2, "new")
	if old, _ := read(trafficBucket{late.Hour, b.AppID}); old[late].Count != 9 {
		t.Fatal("上小时补报错误")
	}
	expired := key
	expired.Hour -= 49 * 3600
	push(expired, 12, 2, "new")
	if old, v := read(trafficBucket{expired.Hour, b.AppID}); len(old) != 0 || v != "" {
		t.Fatal("已过期小时被重建")
	}

	other := testTrafficRedis(t)
	if err := other.push(ctx, trafficBatch{key: {Count: 10}}); err != nil {
		t.Fatal(err)
	}
	if current, _ := read(b); len(current) != 2 || current[key].Count != 6 || current[otherPath].Count != 1<<53+1 {
		t.Fatal("部署、小时或路径隔离错误")
	}
}

func TestTrafficRedisBatches(t *testing.T) {
	r := testTrafficRedis(t)
	ctx := t.Context()
	hour := time.Now().Truncate(time.Hour).Unix()
	batch := trafficBatch{}
	for i := range 501 {
		batch[trafficKey{hour, "app", "rule", "path", fmt.Sprintf("/%d", i)}] = trafficValue{Count: 1}
	}
	batch[trafficKey{hour, "other", "", "other", ""}] = trafficValue{Count: 2}
	if err := r.push(ctx, batch); err != nil {
		t.Fatal(err)
	}
	rows, version, err := r.snapshot(ctx, trafficBucket{hour, "app"})
	if err != nil || len(rows) != 501 || version != "2" {
		t.Fatal(len(rows), version, err)
	}
	if n, err := r.client.SCard(ctx, r.pendingKey(hour)).Result(); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestTrafficPersist(t *testing.T) {
	a, b := testCluster(t)
	r := testTrafficRedis(t)
	ctx, now := t.Context(), time.Now()
	bucket := trafficBucket{now.Truncate(time.Hour).Unix(), "app"}
	k := trafficKey{bucket.Hour, bucket.AppID, "rule", "path", "/a"}
	push := func(key trafficKey, n uint64) {
		t.Helper()
		if err := r.push(ctx, trafficBatch{key: {Count: n}}); err != nil {
			t.Fatal(err)
		}
	}
	pending := func(hour int64) bool {
		t.Helper()
		ok, err := r.client.SIsMember(ctx, r.pendingKey(hour), bucket.AppID).Result()
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	hits := func(hour int64) int {
		t.Helper()
		var rows, n int
		if err := a.store.QueryRowContext(ctx, "SELECT COUNT(*),SUM(hits) FROM gate_traffic_hourly WHERE hour_start=?", hour).Scan(&rows, &n); err != nil || rows != 1 {
			t.Fatal(rows, n, err)
		}
		return n
	}
	push(k, 3)
	old, _, err := r.snapshot(ctx, bucket)
	if err != nil {
		t.Fatal(err)
	}
	r.node = "second"
	push(k, 2)
	batch, version, err := r.snapshot(ctx, bucket)
	if err != nil {
		t.Fatal(err)
	}
	// Lost acknowledgement after commit.
	if err := a.store.saveTraffic(ctx, batch); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for _, s := range []Store{a.store, b.store} {
		go func() { errs <- r.persist(ctx, s, now) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if err := a.store.saveTraffic(ctx, old); err != nil {
		t.Fatal(err)
	}
	if pending(k.Hour) || hits(k.Hour) != 5 {
		t.Fatal("重复或延迟提交改变了累计值")
	}

	lease := r.bucketKey(bucket) + ":lease"
	if err := r.client.Set(ctx, lease, "holder", 30*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	push(k, 3)
	if err := r.finishBucket(ctx, bucket, "expired", version); err != nil {
		t.Fatal(err)
	}
	if owner, err := r.client.Get(ctx, lease).Result(); err != nil || owner != "holder" {
		t.Fatal(owner, err)
	}
	if err := r.finishBucket(ctx, bucket, "holder", version); err != nil {
		t.Fatal(err)
	}
	if !pending(k.Hour) {
		t.Fatal("新版本被旧任务清除")
	}

	late := k
	late.Hour -= 48 * 3600
	push(late, 7)
	if _, err := a.store.ExecContext(ctx, `CREATE TRIGGER fail_traffic BEFORE INSERT ON gate_traffic_hourly FOR EACH ROW
 BEGIN IF NEW.hits=7 THEN SIGNAL SQLSTATE '45000'; END IF; END`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = a.store.Exec("DROP TRIGGER IF EXISTS fail_traffic") })
	if err := r.persist(ctx, a.store, now); err == nil || !pending(late.Hour) || pending(k.Hour) || hits(k.Hour) != 6 {
		t.Fatal("失败的小时应保留，其余正常落库", err)
	}
	if _, err := a.store.ExecContext(ctx, "DROP TRIGGER fail_traffic"); err != nil {
		t.Fatal(err)
	}
	if err := r.persist(ctx, b.store, now); err != nil || pending(late.Hour) || hits(late.Hour) != 7 {
		t.Fatal("未补写", err)
	}
}
