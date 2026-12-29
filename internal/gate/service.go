package gate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
)

type Service struct {
	store  Store
	ID     string
	Engine Engine
	syncMu sync.Mutex
}

func NewService(store Store) *Service { return &Service{store: store, ID: rand.Text()} }

type Grant struct {
	Kind string
	All  bool
	Apps []string
}

var Admin = Grant{Kind: "admin", All: true}

func (g Grant) allows(id string) bool { return g.All || slices.Contains(g.Apps, id) }

var errForbidden = errors.New("无权操作此资源")
var errConflict = errors.New("配置版本已变更，请刷新后再试")
var errDrain = errors.New("请先摘除实例并等待所有节点确认排空")
var errNotFound = errors.New("应用或实例不存在")
var errUnchanged = errors.New("unchanged")

func (s *Service) write(ctx context.Context, change func(*Config, []Node) error) error {
	tx, err := s.store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := load(ctx, tx, true)
	if err != nil {
		return err
	}
	ns, err := nodes(ctx, tx)
	if err != nil {
		return err
	}
	c.Version++
	if err = change(&c, ns); err != nil {
		if errors.Is(err, errUnchanged) {
			return nil
		}
		return err
	}
	edited := ""
	for _, a := range c.Apps {
		if a.Revision == c.Version {
			edited = a.ID
			break
		}
	}
	if err = validateConfig(&c, edited); err != nil {
		return err
	}
	b, err := json.Marshal(c.Apps)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE gate_config SET version=?,apps=? WHERE id=1", c.Version, string(b)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.Engine.Apply(c)
	if err = s.Sync(ctx); err != nil {
		slog.Warn("configuration saved, heartbeat pending")
	}
	return nil
}

// Keep scheduling fields server-owned. Omitting an existing instance is a deletion.
func prepare(a *App, old App, ns []Node, ver int64, g Grant) error {
	if a.TrafficRules == nil {
		a.TrafficRules = old.TrafficRules
	}
	a.TrafficRules = slices.Clone(a.TrafficRules)
	rules := map[string]TrafficRule{}
	for _, r := range old.TrafficRules {
		rules[r.ID] = r
	}
	for i := range a.TrafficRules {
		r := &a.TrafficRules[i]
		if r.ID == "" {
			r.ID = rand.Text()
			continue
		}
		prior, ok := rules[r.ID]
		if !ok {
			return errConflict
		}
		delete(rules, r.ID)
		if r.Mode != prior.Mode || r.matchPath() != prior.Path {
			r.ID = rand.Text()
		}
	}

	existing := map[string]Upstream{}
	for _, u := range old.Upstreams {
		existing[u.ID] = u
	}
	for i := range a.Upstreams {
		u := &a.Upstreams[i]
		if u.ID == "" {
			*u = Upstream{ID: rand.Text(), Code: u.Code, URL: u.URL, Op: ver}
			continue
		}
		prior, ok := existing[u.ID]
		if !ok {
			return errConflict
		}
		delete(existing, u.ID)
		if u.Code != prior.Code {
			return errors.New("实例编码不可修改")
		}
		u.Op = prior.Op
		u.Drain = prior.Drain
		u.Reserved = prior.Reserved
		if u.URL != prior.URL {
			if aggregate(ns, prior).State != "OFFLINE" {
				return errDrain
			}
			u.Op = ver
			u.Drain = ver
			// A changed address must not bring the drained endpoint back under another ID.
			oldAddr, _ := endpoint(prior.URL)
			newAddr, err := endpoint(u.URL)
			if err != nil {
				return err
			}
			if oldAddr != newAddr {
				u.Reserved = []string{oldAddr}
				for _, key := range prior.Reserved {
					if key != newAddr {
						u.Reserved = append(u.Reserved, key)
					}
				}
			}
		}
	}
	for _, u := range existing {
		if g.Kind != "admin" {
			return errForbidden
		}
		if aggregate(ns, u).State != "OFFLINE" {
			return errDrain
		}
	}
	return nil
}

func (s *Service) Save(ctx context.Context, in App, g Grant) (App, error) {
	var result App
	err := s.write(ctx, func(c *Config, ns []Node) error {
		if g.Kind != "admin" && g.Kind != "mcp" {
			return errForbidden
		}
		pos := len(c.Apps)
		var old App
		if in.ID == "" {
			if !g.All {
				return errForbidden
			}
			in.ID = rand.Text()
			if in.Failures == 0 {
				in.Failures = 3
			}
			if in.Cooldown == 0 {
				in.Cooldown = 10
			}
		} else {
			if !g.allows(in.ID) {
				return errForbidden
			}
			pos = slices.IndexFunc(c.Apps, func(a App) bool { return a.ID == in.ID })
			if pos < 0 {
				return errNotFound
			}
			old = c.Apps[pos]
			if old.Revision != in.Revision {
				return errConflict
			}
			if old.Code != in.Code {
				return errors.New("应用编码不可修改")
			}
		}
		in.Revision = c.Version
		in.Upstreams = slices.Clone(in.Upstreams)
		in.Routes = slices.Clone(in.Routes)
		in.Allowed = slices.Clone(in.Allowed)
		if err := prepare(&in, old, ns, c.Version, g); err != nil {
			return err
		}
		if pos == len(c.Apps) {
			c.Apps = append(c.Apps, in)
		} else {
			c.Apps[pos] = in
		}
		result = in
		return nil
	})
	return result, err
}
func (s *Service) Delete(ctx context.Context, id string, revision int64) error {
	return s.write(ctx, func(c *Config, _ []Node) error {
		for i, a := range c.Apps {
			if a.ID != id {
				continue
			}
			if a.Revision != revision {
				return errConflict
			}
			if a.Enabled || len(a.Upstreams) > 0 {
				return errors.New("删除前请停用应用并清空实例")
			}
			c.Apps = slices.Delete(c.Apps, i, i+1)
			return nil
		}
		return errNotFound
	})
}

// A zero expected version starts a drain. Online requires the matching drain version.
func (s *Service) Schedule(ctx context.Context, code, key string, expected int64, g Grant) (int64, error) {
	var op int64
	err := s.write(ctx, func(c *Config, _ []Node) error {
		if g.Kind != "admin" && g.Kind != "deploy" {
			return errForbidden
		}
		for i := range c.Apps {
			a := &c.Apps[i]
			if a.Code != code {
				continue
			}
			if !g.allows(a.ID) {
				return errForbidden
			}
			for j := range a.Upstreams {
				u := &a.Upstreams[j]
				if u.Code != key {
					continue
				}
				if expected == 0 {
					if u.Drain != 0 {
						op = u.Drain
						return errUnchanged
					}
					u.Drain = c.Version
				} else {
					if u.Drain != expected {
						return errConflict
					}
					u.Drain = 0
					u.Reserved = nil
				}
				op = c.Version
				u.Op = op
				a.Revision = op
				return nil
			}
		}
		return errNotFound
	})
	return op, err
}
