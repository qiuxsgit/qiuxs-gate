package gate

import (
	"bytes"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type bearerClient string

func (b bearerClient) RoundTrip(r *http.Request) (*http.Response, error) {
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}
func TestManagement(t *testing.T) {
	a, b := testCluster(t)
	ctx := t.Context()
	if err := a.Bootstrap(ctx, "unit-test-password"); err != nil {
		t.Fatal(err)
	}
	app, err := a.Save(ctx, fresh(), Admin)
	if err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	var cookie *http.Cookie
	do := func(method, path string, v any, key string, want int) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(v)
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		} else if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d expected %d", path, w.Code, want)
		}
		return w
	}
	do("GET", "/api/state", nil, "", 401)
	w := do("POST", "/api/login", map[string]string{"Password": "unit-test-password"}, "", 200)
	cookie = w.Result().Cookies()[0]
	do("GET", "/api/state", nil, "", 200)
	issue := func(g Grant) Issued {
		t.Helper()
		w := do("POST", "/api/tokens", Token{Name: "ci", Grant: g}, "", 200)
		var out Issued
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || out.Secret == "" {
			t.Fatal("bad secret")
		}
		if strings.Contains(do("GET", "/api/tokens", nil, "", 200).Body.String(), out.Secret) {
			t.Fatal("exposed token")
		}
		return out
	}
	dep := issue(Grant{Kind: "deploy", Apps: []string{app.ID}})
	agent := issue(Grant{Kind: "mcp", Apps: []string{app.ID}})
	global := issue(Grant{Kind: "deploy", All: true})
	for _, g := range []Grant{
		{Kind: "deploy"},
		{Kind: "deploy", All: true, Apps: []string{app.ID}},
		{Kind: "deploy", Apps: []string{app.ID, app.ID}},
	} {
		do("POST", "/api/tokens", Token{Name: "ci", Grant: g}, "", 409)
	}
	path := "/api/apps/mall/upstreams/web1"
	do("GET", path, nil, global.Secret, 200)
	do("POST", "/mcp", nil, global.Secret, 401)
	do("POST", path+"/drain", nil, agent.Secret, 401)
	do("POST", path+"/drain", nil, dep.Secret, 200)
	do("POST", "/mcp", nil, dep.Secret, 401)
	server := httptest.NewServer(b.Handler())
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerClient(agent.Secret)}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func(c *mcp.ClientSession) { _ = c.Close() }(sess)
	invoke := func(tool string, args any, fail bool) {
		t.Helper()
		out, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil || out.IsError != fail {
			t.Fatalf("%s: %v %v", tool, out, err)
		}
	}
	invoke("query_instances", map[string]string{"code": "mall"}, false)
	invoke("get_application", map[string]string{"code": "ungranted"}, true)
	invoke("save_application", fresh(), true)
	do("DELETE", "/api/tokens/"+agent.ID, nil, "", 200)
	req := httptest.NewRequest("POST", "/mcp", nil)
	req.Header.Set("Authorization", "Bearer "+agent.Secret)
	out := httptest.NewRecorder()
	b.Handler().ServeHTTP(out, req)
	if out.Code != 401 {
		t.Fatal("revoked token accepted")
	}
	do("GET", path, nil, dep.Secret, 200)

	all := issue(Grant{Kind: "mcp", All: true})
	adminSession, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerClient(all.Secret)}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = adminSession.Close() }()
	sess = adminSession
	next := fresh()
	next.Name = "图片"
	next.Code = "photo"
	next.Routes[0].Path = "/photo"
	next.Upstreams[0].URL = "http://photo"
	next.Upstreams[1].URL = "http://photo2"
	invoke("save_application", next, false)
	invoke("get_application", map[string]string{"code": "photo"}, false)
	photo := "/api/apps/photo/upstreams/web1"
	do("GET", photo, nil, dep.Secret, 404)
	do("POST", photo+"/drain", nil, dep.Secret, 403)
	do("GET", photo, nil, global.Secret, 200)
	w = do("POST", photo+"/drain", nil, global.Secret, 200)
	var drain struct{ DrainVersion int64 }
	if err := json.Unmarshal(w.Body.Bytes(), &drain); err != nil {
		t.Fatal(err)
	}
	do("POST", photo+"/online", drain, global.Secret, 200)
	do("DELETE", "/api/tokens/"+global.ID, nil, "", 200)
	do("GET", photo, nil, global.Secret, 401)
	next.Code = "gallery"
	next.Routes[0].Path = "/photo/deep"
	next.Upstreams = nil
	next.Enabled = false
	invoke("save_application", next, true)
}

func TestTrafficRuleSave(t *testing.T) {
	a, b := testCluster(t)
	ctx := t.Context()
	save := func(app App) App {
		t.Helper()
		saved, err := a.Save(ctx, app, Admin)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	app := fresh()
	app.TrafficRules = []TrafficRule{{Name: "用户", Mode: "prefix", Path: "/api/user/", Enabled: true}}
	saved := save(app)
	r := saved.TrafficRules[0]
	if r.ID == "" || r.Path != "/api/user" || app.TrafficRules[0].ID != "" {
		t.Fatal("expected server-assigned ID and normalized copy", r)
	}
	for _, rules := range [][]TrafficRule{
		{{ID: "forged", Name: "伪造", Mode: "exact", Path: "/"}},
		{r, {ID: r.ID, Name: "重复", Mode: "exact", Path: "/"}},
	} {
		invalid := saved
		invalid.TrafficRules = rules
		if _, err := a.Save(ctx, invalid, Admin); err != errConflict {
			t.Fatal("expected conflict for invalid ID", err)
		}
	}
	saved.TrafficRules[0].Path = "/api/account"
	moved := save(saved)
	movedID := moved.TrafficRules[0].ID
	if movedID == "" || movedID == r.ID {
		t.Fatal("path change reused ID")
	}
	moved.TrafficRules[0].Mode = "exact"
	changed := save(moved)
	id := changed.TrafficRules[0].ID
	if id == "" || id == movedID {
		t.Fatal("mode change reused ID")
	}

	token, err := a.issue(ctx, Token{Name: "test", Grant: Grant{Kind: "mcp", Apps: []string{saved.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(a.Handler())
	defer server.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	sess, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerClient(token.Secret)}, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	saveMCP := func(in App) App {
		t.Helper()
		out, err := sess.CallTool(ctx, &mcp.CallToolParams{Name: "save_application", Arguments: in})
		if err != nil || out.IsError {
			t.Fatal(out, err)
		}
		var result App
		data, err := json.Marshal(out.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	changed.TrafficRules[0].Name = "账户"
	renamed := saveMCP(changed)
	if len(renamed.TrafficRules) != 1 || renamed.TrafficRules[0].ID != id || renamed.TrafficRules[0].Name != "账户" {
		t.Fatal("rename lost rule identity", renamed.TrafficRules)
	}
	renamed.TrafficRules = nil
	omitted := saveMCP(renamed)
	if err := b.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if r, ok := b.Engine.config.Apps[0].trafficRule("/api/account"); !ok || r.ID != id || r.Name != "账户" {
		t.Fatal("second node missing rule", r)
	}
	clear := omitted
	clear.TrafficRules = []TrafficRule{}
	cleared := saveMCP(clear)
	if len(omitted.TrafficRules) != 1 || len(cleared.TrafficRules) != 0 {
		t.Fatal("规则更新语义错误")
	}
}

func TestBootstrapLength(t *testing.T) {
	s, _ := testCluster(t)
	ctx := t.Context()
	for _, tc := range []struct {
		password string
		valid    bool
	}{
		{"12345678", false}, {"123456789", true}, {strings.Repeat("秋", 8), false}, {strings.Repeat("渡", 9), true},
		{strings.Repeat("a", 72), true}, {strings.Repeat("a", 73), false},
	} {
		if _, err := s.store.ExecContext(ctx, "DELETE FROM gate_admin"); err != nil {
			t.Fatal(err)
		}
		if err := s.Bootstrap(ctx, tc.password); (err == nil) != tc.valid {
			t.Errorf("characters=%d bytes=%d expected accepted=%t", len([]rune(tc.password)), len(tc.password), tc.valid)
		}
	}
}

func TestTrafficAuth(t *testing.T) {
	a, _ := testCluster(t)
	ctx := t.Context()
	if err := a.Bootstrap(ctx, "unit-test-password"); err != nil {
		t.Fatal(err)
	}
	h := a.Handler()
	var cookie *http.Cookie
	get := func(query, token string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/traffic?"+query, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d want %d", query, w.Code, want)
		}
	}
	const valid = "from=0&to=3600"
	get(valid, "", 401)
	for _, kind := range []string{"deploy", "mcp"} {
		token, err := a.issue(ctx, Token{Name: "test", Grant: Grant{Kind: kind, All: true}})
		if err != nil {
			t.Fatal(err)
		}
		get(valid, token.Secret, 401)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"Password":"unit-test-password"}`)))
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	cookie = w.Result().Cookies()[0]
	get(valid, "", 200)
	get(valid+"&appId=a&ruleId=r&search=%25&page=1&size=100", "", 200)
	for _, q := range []string{"", "to=3600", "from=a&to=3600", "from=1&to=3600", "from=0&to=3599", "from=3600&to=3600", "from=7200&to=3600", valid + "&ruleId=r", valid + "&appId=a&search=a", valid + "&page=0", valid + "&page=x", valid + "&size=-1", valid + "&size=101", valid + "&size=", valid + "&page=9223372036854775807"} {
		get(q, "", 400)
	}
}
