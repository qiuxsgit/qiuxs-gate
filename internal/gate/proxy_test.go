package gate

import (
	"bufio"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func sample(url string) App {
	return App{ID: "a", Code: "mall", Name: "商城", Enabled: true, Allowed: []string{"/api", "/ws"}, Routes: []Route{{Domain: "api.test", Path: "/mall", Strip: true, Enabled: true}}, Upstreams: []Upstream{{ID: "1", Code: "web1", URL: url, Op: 1}}, Failures: 3, Cooldown: 10}
}
func TestRules(t *testing.T) {
	a := sample("http://one")
	b := sample("http://two")
	b.ID = "b"
	b.Code = "two"
	b.Upstreams[0].ID = "2"
	for _, tc := range []struct {
		path, domain string
		ok           bool
	}{{"/mall/order", "API.test", false}, {"/mallard", "", true}, {"", "other.test", true}, {"", "", false}} {
		b.Routes[0] = Route{Domain: tc.domain, Path: tc.path, Header: "X-App", Value: "other", Enabled: true}
		if err := Validate(&Config{Apps: []App{a, b}}); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	b.Routes[0].Domain = "other.test"
	b.Upstreams[0].URL = "http://ONE:80"
	if Validate(&Config{Apps: []App{a, b}}) == nil {
		t.Fatal("duplicate upstream")
	}
}
func call(e http.Handler, m, path string) int {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(m, "http://api.test"+path, nil)
	e.ServeHTTP(w, r)
	return w.Code
}
func TestProxy(t *testing.T) {
	var calls atomic.Int32
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(502) }))
	defer fail.Close()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RequestURI != "/api/list?q=1" {
			t.Errorf("url %s", r.RequestURI)
		}
		w.WriteHeader(201)
	}))
	defer ok.Close()
	a := sample(fail.URL)
	a.Upstreams = append(a.Upstreams, Upstream{ID: "2", URL: ok.URL, Code: "web2", Op: 1})
	for _, tc := range []struct {
		m, path string
		want    int
	}{{"GET", "/mall/api/list?q=1", 201}, {"POST", "/mall/api/list?q=1", 502}, {"GET", "/mall/admin", 404}, {"GET", "/mall/apiX", 404}, {"GET", "/mall/api/%2e%2e/admin", 400}, {"GET", "/mall/api%252Fadmin", 400}, {"GET", "/mallard/api", 404}} {
		e := new(Engine)
		e.Apply(Config{Version: 1, Apps: []App{a}})
		if got := call(e, tc.m, tc.path); got != tc.want {
			t.Errorf("%+v got %d", tc, got)
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
	a.Upstreams = a.Upstreams[:1]
	e := new(Engine)
	e.Apply(Config{Version: 1, Apps: []App{a}})
	for _, want := range []int{502, 502, 502, 503} {
		if call(e, "GET", "/mall/api") != want {
			t.Fatal(want)
		}
	}
}
func TestStreams(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			u := websocket.Upgrader{}
			c, err := u.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.Close() }()
			for {
				m, b, err := c.ReadMessage()
				if err != nil {
					return
				}
				if c.WriteMessage(m, b) != nil {
					return
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: now\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer s.Close()
	a := sample(s.URL)
	a.Routes[0].Domain = ""
	e := new(Engine)
	e.Apply(Config{Version: 1, Apps: []App{a}})
	p := httptest.NewServer(e)
	defer p.Close()
	res, err := (&http.Client{Timeout: 3 * time.Second}).Get(p.URL + "/mall/api")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if line, _ := bufio.NewReader(res.Body).ReadString('\n'); line != "data: now\n" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatal(line)
	}
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(p.URL, "http")+"/mall/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	a.Upstreams[0].Drain = 2
	e.Apply(Config{Version: 2, Apps: []App{a}})
	if call(e, "GET", "/mall/api") != 503 {
		t.Fatal("new request after drain")
	}
	if err = c.WriteMessage(1, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, b, err := c.ReadMessage()
	if err != nil || string(b) != "ping" {
		t.Fatal(err)
	}
	if n := e.Report().Counts["1"]; n.WS != 1 || n.SSE != 1 || n.HTTP != 0 {
		t.Fatal(n)
	}
}
