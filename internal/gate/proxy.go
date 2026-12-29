package gate

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Counts struct {
	HTTP, WS, SSE int
	Cooling       bool
}
type Report struct {
	Traffic *TrafficHealth
	Version int64
	Counts  map[string]Counts
}
type runtimeState struct {
	op       int64
	counts   Counts
	failures int
	until    time.Time
	probing  bool
}

// Selection and registration share the same lock as configuration changes.
// No network I/O is performed under the lock.
type Engine struct {
	worker  *trafficWorker
	traffic *trafficCounter
	mu      sync.Mutex
	config  Config
	states  map[string]*runtimeState
	next    map[string]int
}

func (e *Engine) Apply(c Config) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.states != nil && e.config.Version >= c.Version {
		return
	}
	states := map[string]*runtimeState{}
	next := map[string]int{}
	for _, a := range c.Apps {
		next[a.ID] = e.next[a.ID]
		for _, u := range a.Upstreams {
			st := e.states[u.ID]
			if st == nil {
				st = &runtimeState{}
			}
			if st.op != u.Op {
				*st = runtimeState{op: u.Op, counts: st.counts}
			}
			states[u.ID] = st
		}
	}
	e.states = states
	e.next = next
	e.config = c
}
func (e *Engine) Report() Report {
	e.mu.Lock()
	defer e.mu.Unlock()
	r := Report{Traffic: e.worker.health(), Version: e.config.Version, Counts: map[string]Counts{}}
	for id, s := range e.states {
		n := s.counts
		n.Cooling = s.probing || time.Now().Before(s.until)
		r.Counts[id] = n
	}
	return r
}

type attempt struct {
	engine *Engine
	app    App
	up     Upstream
	state  *runtimeState
	kind   string
	status int
}

func (e *Engine) selectUp(a App, skip string) *attempt {
	for i := 0; i < len(a.Upstreams); i++ {
		idx := (e.next[a.ID] + i) % len(a.Upstreams)
		u := a.Upstreams[idx]
		s := e.states[u.ID]
		if u.Drain != 0 || u.ID == skip || s.probing || time.Now().Before(s.until) {
			continue
		}
		s.probing = !s.until.IsZero()
		e.next[a.ID] = (idx + 1) % len(a.Upstreams)
		s.counts.HTTP++
		return &attempt{engine: e, app: a, up: u, state: s}
	}
	return nil
}
func (t *attempt) release() {
	if t.state == nil {
		return
	}
	n := &t.state.counts
	switch t.kind {
	case "ws":
		n.WS--
	case "sse":
		n.SSE--
	default:
		n.HTTP--
	}
	t.state = nil
}

var transport = func() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	tr.ResponseHeaderTimeout = 60 * time.Second
	return tr
}()

func (t *attempt) RoundTrip(r *http.Request) (*http.Response, error) {
	for pass := 0; ; pass++ {
		target, _ := url.Parse(t.up.URL)
		req := r.Clone(r.Context())
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		req.Host = target.Host
		res, err := transport.RoundTrip(req)
		t.status = 502
		if res != nil {
			t.status = res.StatusCode
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.status = 504
		}
		failed := err != nil || t.status == 502 || t.status == 503 || t.status == 504
		canceled := r.Context().Err() != nil
		e := t.engine
		e.mu.Lock()
		s := t.state
		if s.op == t.up.Op {
			s.probing = false
			if !canceled {
				if failed {
					s.failures++
					if s.failures >= t.app.Failures {
						s.until = time.Now().Add(time.Duration(t.app.Cooldown) * time.Second)
					}
				} else {
					s.failures = 0
					s.until = time.Time{}
				}
			}
		}
		var other *attempt
		if failed && !canceled && pass == 0 && !t.app.NoRetry && (r.Method == "GET" || r.Method == "HEAD") && r.Body == nil {
			// Never retry using an obsolete snapshot after an edit or drain.
			for _, a := range e.config.Apps {
				if a.ID == t.app.ID && a.Revision == t.app.Revision && a.Enabled {
					other = e.selectUp(a, t.up.ID)
					break
				}
			}
		}
		if other != nil {
			prior, reason := t.up.Code, t.status
			t.release()
			*t = *other
			e.mu.Unlock()
			if res != nil {
				_ = res.Body.Close()
			}
			slog.Warn("switch upstream", "app", t.app.Code, "from", prior, "to", t.up.Code, "status", reason)
			continue
		}
		e.mu.Unlock()
		return res, err
	}
}

func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	e.mu.Lock()
	a, p, code := e.config.match(r)
	var t *attempt
	if code == 0 {
		t = e.selectUp(a, "")
		if t == nil {
			code = 503
		}
	}
	e.mu.Unlock()
	if code != 0 {
		http.Error(w, http.StatusText(code), code)
		return
	}
	if e.traffic != nil {
		e.traffic.record(start, a, p)
	}
	defer func() {
		e.mu.Lock()
		t.release()
		e.mu.Unlock()
		slog.Info("proxy", "app", a.Code, "instance", t.up.Code, "status", t.status, "duration", time.Since(start))
	}()
	proxy := httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Path = p
			pr.Out.URL.RawPath = ""
			pr.SetXForwarded()
		},
		Transport: t,
		ErrorLog:  slog.NewLogLogger(slog.Default().Handler(), slog.LevelWarn),
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			code := t.status
			if code != 504 {
				code = 502
			}
			http.Error(w, http.StatusText(code), code)
		},
		ModifyResponse: func(res *http.Response) error {
			content, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
			e.mu.Lock()
			defer e.mu.Unlock()
			if res.StatusCode == 101 {
				t.kind = "ws"
				t.state.counts.HTTP--
				t.state.counts.WS++
			} else if strings.EqualFold(strings.TrimSpace(content), "text/event-stream") {
				res.Header.Set("X-Accel-Buffering", "no")
				t.kind = "sse"
				t.state.counts.HTTP--
				t.state.counts.SSE++
			}
			return nil
		},
	}
	proxy.ServeHTTP(w, r)
}
