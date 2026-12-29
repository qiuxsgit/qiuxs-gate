package gate

import (
	"log/slog"
	"strings"
	"sync"
	"time"
)

type trafficKey struct {
	Hour                      int64
	AppID, RuleID, Kind, Path string
}

type trafficValue struct {
	Count      uint64
	Code, Name string
	Revision   int64
}

type trafficBatch map[trafficKey]trafficValue

type trafficEntry struct {
	key trafficKey
	trafficValue
}

type trafficHour struct {
	values map[trafficKey]*trafficEntry
	dirty  map[*trafficEntry]struct{}
	paths  map[string]int
}

type trafficCounter struct {
	mu    sync.Mutex
	hours map[int64]*trafficHour
}

func newTrafficCounter() *trafficCounter {
	return &trafficCounter{hours: make(map[int64]*trafficHour)}
}

func (c *trafficCounter) record(at time.Time, a App, path string) {
	k := trafficKey{Hour: at.Truncate(time.Hour).Unix(), AppID: a.ID, Kind: "other"}
	rule, matched := a.trafficRule(path)
	if matched {
		k.RuleID, k.Kind, k.Path = rule.ID, "path", path
		if len(path) > 1024 {
			k.Kind, k.Path = "overflow", ""
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.hours[k.Hour]
	if h == nil {
		h = &trafficHour{
			values: make(map[trafficKey]*trafficEntry),
			dirty:  make(map[*trafficEntry]struct{}),
			paths:  make(map[string]int),
		}
		c.hours[k.Hour] = h
	}
	v := h.values[k]
	if v == nil && k.Kind == "path" && h.paths[a.ID] >= 10000 {
		k.Kind, k.Path = "overflow", ""
		v = h.values[k]
	}
	if v == nil {
		if k.Kind == "path" {
			h.paths[a.ID]++
			// Avoid retaining the original request URI and query string.
			k.Path = strings.Clone(k.Path)
		}
		v = &trafficEntry{key: k}
		h.values[k] = v
	}
	h.dirty[v] = struct{}{}
	v.Count++
	if a.Revision >= v.Revision {
		v.Code, v.Name, v.Revision = a.Code, rule.Name, a.Revision
	}
}

func (c *trafficCounter) pending(now time.Time) trafficBatch {
	c.mu.Lock()
	dropped := 0
	batch := trafficBatch{}
	for hour, h := range c.hours {
		if hour < now.Truncate(time.Hour).Unix()-3600 {
			dropped += len(h.dirty)
			delete(c.hours, hour)
			continue
		}
		for v := range h.dirty {
			batch[v.key] = v.trafficValue
		}
	}
	c.mu.Unlock()
	if dropped > 0 {
		slog.Warn("访问统计丢弃过期待上报项", "items", dropped)
	}
	return batch
}

func (c *trafficCounter) ack(sent trafficBatch) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range sent {
		if h := c.hours[k.Hour]; h != nil {
			if current := h.values[k]; current != nil && current.Count == v.Count {
				delete(h.dirty, current)
			}
		}
	}
}
