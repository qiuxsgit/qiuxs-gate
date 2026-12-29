package gate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type trafficBucket struct {
	Hour  int64
	AppID string
}

type trafficRedis struct {
	client       *redis.Client
	prefix, node string
}

func (r *trafficRedis) pendingKey(hour int64) string {
	return fmt.Sprintf("%s:pending:%d", r.prefix, hour)
}

func (r *trafficRedis) bucketKey(b trafficBucket) string {
	return fmt.Sprintf("%s:hour:%d:%s", r.prefix, b.Hour, b.AppID)
}

// Compare unsigned decimal counts without rounding them to Lua doubles.
var pushTraffic = redis.NewScript(`
if tonumber(redis.call('TIME')[1]) >= tonumber(ARGV[1]) then return 0 end
local changed = 0
for i = 3, #ARGV, 2 do
  local old = redis.call('HGET', KEYS[1], ARGV[i])
  local before = old and old:match('"Count":(%d+)') or '0'
  local after = ARGV[i+1]:match('"Count":(%d+)')
  if #after > #before or (#after == #before and after > before) then
    redis.call('HSET', KEYS[1], ARGV[i], ARGV[i+1])
    changed = 1
  end
end
if changed == 1 then
  redis.call('HINCRBY', KEYS[1], 'version', 1)
  redis.call('SADD', KEYS[2], ARGV[2])
  redis.call('EXPIREAT', KEYS[1], ARGV[1])
  redis.call('EXPIREAT', KEYS[2], ARGV[1])
end
return changed
`)

func (r *trafficRedis) push(ctx context.Context, batch trafficBatch) error {
	groups := make(map[trafficBucket][]trafficKey)
	for key := range batch {
		b := trafficBucket{key.Hour, key.AppID}
		groups[b] = append(groups[b], key)
	}
	for b, keys := range groups {
		targets := []string{r.bucketKey(b), r.pendingKey(b.Hour)}
		for chunk := range slices.Chunk(keys, 500) {
			args := make([]any, 0, 2+2*len(chunk))
			args = append(args, b.Hour+49*3600, b.AppID)
			for _, k := range chunk {
				// Generated IDs and kind cannot contain NUL. Keep the path's raw bytes last.
				field := strings.Join([]string{r.node, k.RuleID, k.Kind, k.Path}, "\x00")
				value, err := json.Marshal(batch[k])
				if err != nil {
					return err
				}
				args = append(args, field, value)
			}
			if err := pushTraffic.Run(ctx, r.client, targets, args...).Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *trafficRedis) snapshot(ctx context.Context, b trafficBucket) (trafficBatch, string, error) {
	fields, err := r.client.HGetAll(ctx, r.bucketKey(b)).Result()
	if err != nil {
		return nil, "", err
	}
	version := fields["version"]
	delete(fields, "version")
	batch := trafficBatch{}
	for field, raw := range fields {
		parts := strings.SplitN(field, "\x00", 4)
		if len(parts) != 4 {
			return nil, "", errors.New("invalid traffic field")
		}
		k := trafficKey{b.Hour, b.AppID, parts[1], parts[2], parts[3]}
		var v trafficValue
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, "", err
		}
		total := batch[k]
		total.Count += v.Count
		if v.Revision >= total.Revision {
			total.Code, total.Name, total.Revision = v.Code, v.Name, v.Revision
		}
		batch[k] = total
	}
	return batch, version, nil
}

var finishTraffic = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[2] ~= '' and redis.call('HGET', KEYS[2], 'version') == ARGV[2] then
  redis.call('SREM', KEYS[3], ARGV[3])
end
return redis.call('DEL', KEYS[1])
`)

func (r *trafficRedis) finishBucket(ctx context.Context, b trafficBucket, owner, version string) error {
	key := r.bucketKey(b)
	return finishTraffic.Run(ctx, r.client, []string{key + ":lease", key, r.pendingKey(b.Hour)}, owner, version, b.AppID).Err()
}

func (r *trafficRedis) persistBucket(ctx context.Context, store Store, b trafficBucket) error {
	owner := rand.Text()
	ok, err := r.client.SetNX(ctx, r.bucketKey(b)+":lease", owner, 30*time.Second).Result()
	if err != nil || !ok {
		return err
	}
	batch, version, err := r.snapshot(ctx, b)
	if err == nil {
		err = store.saveTraffic(ctx, batch)
	}
	if err != nil {
		version = ""
	} // Release only. A later run must retry this bucket.
	return errors.Join(err, r.finishBucket(ctx, b, owner, version))
}

func (r *trafficRedis) persist(ctx context.Context, store Store, now time.Time) error {
	pipe := r.client.Pipeline()
	var pending [49]*redis.StringSliceCmd
	start := now.Truncate(time.Hour).Unix() - 48*3600
	for i := range pending {
		pending[i] = pipe.SMembers(ctx, r.pendingKey(start+int64(i)*3600))
	}
	_, firstErr := pipe.Exec(ctx)
	for i, cmd := range pending {
		for _, app := range cmd.Val() {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			b := trafficBucket{start + int64(i)*3600, app}
			if err := r.persistBucket(ctx, store, b); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}
