package gate

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

type Store struct{ *sql.DB }

//go:embed schema.sql
var schema string

func (s Store) Init(ctx context.Context) error {
	for _, q := range strings.Split(schema, ";") {
		if strings.TrimSpace(q) != "" {
			if _, err := s.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	return nil
}

type Node struct {
	ID    string
	Fresh bool
	Seen  string
	Report
}
type Snapshot struct {
	Config
	Nodes  []Node
	Status map[string]Status
}
type Status struct {
	State    string            `json:"state"`
	Op       int64             `json:"operationVersion"`
	Drain    int64             `json:"drainVersion"`
	Applied  bool              `json:"allApplied"`
	Complete bool              `json:"statsComplete"`
	Total    *Counts           `json:"counts"`
	Reports  map[string]Counts `json:"nodes"`
}

func load(ctx context.Context, tx *sql.Tx, lock bool) (Config, error) {
	var c Config
	var b []byte
	q := "SELECT version, apps FROM gate_config WHERE id=1"
	if lock {
		q += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, q).Scan(&c.Version, &b)
	if err == nil {
		err = json.Unmarshal(b, &c.Apps)
	}
	return c, err
}
func nodes(ctx context.Context, tx *sql.Tx) ([]Node, error) {
	rows, err := tx.QueryContext(ctx, "SELECT id,DATE_FORMAT(seen,'%Y-%m-%d %H:%i:%s'),seen>=NOW(6)-INTERVAL 5 SECOND,report FROM gate_nodes ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Node{}
	for rows.Next() {
		var n Node
		var data []byte
		if err = rows.Scan(&n.ID, &n.Seen, &n.Fresh, &data); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(data, &n.Report); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	tx, err := s.store.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return Snapshot{}, err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := load(ctx, tx, false)
	if err != nil {
		return Snapshot{}, err
	}
	ns, err := nodes(ctx, tx)
	if err != nil {
		return Snapshot{}, err
	}
	out := Snapshot{Config: c, Nodes: ns, Status: map[string]Status{}}
	for _, a := range c.Apps {
		for _, u := range a.Upstreams {
			out.Status[u.ID] = aggregate(ns, u)
		}
	}
	return out, tx.Commit()
}
func aggregate(ns []Node, u Upstream) Status {
	st := Status{State: "ONLINE", Op: u.Op, Drain: u.Drain, Applied: len(ns) > 0, Complete: len(ns) > 0, Reports: map[string]Counts{}}
	var total Counts
	for _, n := range ns {
		cnt, ok := n.Counts[u.ID]
		if !n.Fresh || n.Version < u.Op || !ok {
			st.Applied = false
			st.Complete = false
			continue
		}
		st.Reports[n.ID] = cnt
		total.HTTP += cnt.HTTP
		total.WS += cnt.WS
		total.SSE += cnt.SSE
		total.Cooling = total.Cooling || cnt.Cooling
	}
	if st.Complete {
		st.Total = &total
	}
	if u.Drain != 0 {
		st.State = "DRAINING"
		if st.Complete && total.HTTP+total.WS+total.SSE == 0 {
			st.State = "OFFLINE"
		}
	}
	return st
}

// The registration and initial config read share the writer lock.
func (s *Service) Start(ctx context.Context) error {
	tx, err := s.store.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	c, err := load(ctx, tx, true)
	if err != nil {
		return err
	}
	if err = Validate(&c); err != nil {
		return err
	}
	s.Engine.Apply(c)
	b, err := json.Marshal(s.Engine.Report())
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO gate_nodes VALUES (?,NOW(6),?)", s.ID, string(b)); err != nil {
		return err
	}
	return tx.Commit()
}

var ErrRemoved = errors.New("节点注册已移除")

func (s *Service) Sync(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	var version int64
	if err := s.store.QueryRowContext(ctx, "SELECT version FROM gate_config WHERE id=1").Scan(&version); err != nil {
		return err
	}
	if version > s.Engine.Report().Version {
		var c Config
		var b []byte
		if err := s.store.QueryRowContext(ctx, "SELECT version,apps FROM gate_config WHERE id=1").Scan(&c.Version, &b); err != nil {
			return err
		}
		if err := json.Unmarshal(b, &c.Apps); err != nil {
			return err
		}
		if err := Validate(&c); err != nil {
			return err
		}
		s.Engine.Apply(c)
	}
	b, err := json.Marshal(s.Engine.Report())
	if err != nil {
		return err
	}
	res, err := s.store.ExecContext(ctx, "UPDATE gate_nodes SET seen=NOW(6),report=? WHERE id=?", string(b), s.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrRemoved
	}
	return err
}
func (s *Service) Leave(ctx context.Context) error {
	_, err := s.store.ExecContext(ctx, "DELETE FROM gate_nodes WHERE id=?", s.ID)
	return err
}
