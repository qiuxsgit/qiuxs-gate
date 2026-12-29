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
