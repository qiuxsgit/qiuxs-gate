package gate

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

type TrafficHealth struct{ Enabled, Failed bool }

type trafficWorker struct {
	redis                     trafficRedis
	store                     Store
	counter                   *trafficCounter
	pushFailed, persistFailed atomic.Bool
	cancel                    context.CancelFunc
	wg                        sync.WaitGroup
}

func (w *trafficWorker) health() *TrafficHealth {
	if w == nil {
		return &TrafficHealth{}
	}
	return &TrafficHealth{Enabled: true, Failed: w.pushFailed.Load() || w.persistFailed.Load()}
}

// StartTraffic runs once before the HTTP listeners start serving.
func (s *Service) StartTraffic(url, prefix string) {
	if url == "" {
		return
	}
	w := &trafficWorker{store: s.store}
	s.Engine.worker = w
	opts, err := redis.ParseURL(url)
	// go-redis parses pool limits as int but panics on int32 overflow in NewClient.
	if err != nil || strings.TrimSpace(prefix) == "" ||
		opts.MaxActiveConns < 0 || opts.MaxActiveConns > math.MaxInt32 ||
		opts.MaxIdleConns < 0 || opts.MaxIdleConns > math.MaxInt32 {
		w.pushFailed.Store(true)
		slog.Warn("访问统计 Redis 配置或部署前缀无效")
		return
	}
	opts.ContextTimeoutEnabled = true
	opts.PoolSize, opts.MinIdleConns = 2, 0 // One connection per loop.
	opts.DialTimeout, opts.ReadTimeout, opts.WriteTimeout = time.Second, time.Second, time.Second
	opts.DialerRetries, opts.MaxRetries = 1, -1
	w.redis = trafficRedis{client: redis.NewClient(opts), prefix: prefix, node: s.ID}
	w.counter = newTrafficCounter()
	s.Engine.traffic = w.counter
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	w.wg.Go(func() { trafficLoop(ctx, time.Second, 2*time.Second, w.flush) })
	w.wg.Go(func() { trafficLoop(ctx, time.Minute, 25*time.Second, w.persist) })
}

func trafficLoop(ctx context.Context, interval, timeout time.Duration, run func(context.Context) error) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			task, cancel := context.WithTimeout(ctx, timeout)
			_ = run(task)
			cancel()
		}
	}
}

func (w *trafficWorker) flush(ctx context.Context) error {
	batch := w.counter.pending(time.Now())
	err := w.redis.push(ctx, batch)
	w.pushFailed.Store(err != nil)
	if err != nil {
		slog.Warn("访问统计上报失败", "pending", len(batch))
		return err
	}
	w.counter.ack(batch)
	return nil
}

func (w *trafficWorker) persist(ctx context.Context) error {
	err := w.redis.persist(ctx, w.store, time.Now())
	w.persistFailed.Store(err != nil)
	if err != nil {
		slog.Warn("访问统计落库失败")
	}
	return err
}

func (s *Service) StopTraffic(ctx context.Context) error {
	w := s.Engine.worker
	if w == nil || w.cancel == nil {
		return nil
	}
	w.cancel()
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return errors.Join(w.flush(ctx), w.redis.client.Close())
	case <-ctx.Done():
		return errors.Join(ctx.Err(), w.redis.client.Close())
	}
}
