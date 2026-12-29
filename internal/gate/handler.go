package gate

import (
	"encoding/json"
	"errors"
	"github.com/go-sql-driver/mysql"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func deny(w http.ResponseWriter) { http.Error(w, "认证失败", http.StatusUnauthorized) }
func decode(w http.ResponseWriter, r *http.Request, x any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(x) != nil {
		http.Error(w, "请求格式错误", 400)
		return false
	}
	return true
}
func respond(w http.ResponseWriter, x any, err error) {
	if err != nil {
		code := 409
		var dbErr *mysql.MySQLError
		switch {
		case errors.Is(err, errNotFound):
			code = 404
		case errors.Is(err, errForbidden):
			code = 403
		case errors.As(err, &dbErr):
			http.Error(w, "数据库操作失败", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(x)
}
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.admin(s.logout))
	mux.HandleFunc("GET /api/traffic", s.admin(s.traffic))
	mux.HandleFunc("GET /api/state", s.admin(func(w http.ResponseWriter, r *http.Request) { v, err := s.Snapshot(r.Context()); respond(w, v, err) }))
	mux.HandleFunc("POST /api/apps", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var a App
		if !decode(w, r, &a) {
			return
		}
		v, err := s.Save(r.Context(), a, Admin)
		respond(w, v, err)
	}))
	mux.HandleFunc("DELETE /api/apps/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		rev, _ := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		respond(w, true, s.Delete(r.Context(), r.PathValue("id"), rev))
	}))
	mux.HandleFunc("DELETE /api/nodes/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		res, err := s.store.ExecContext(r.Context(), "DELETE FROM gate_nodes WHERE id=? AND seen<NOW(6)-INTERVAL 5 SECOND", r.PathValue("id"))
		if err == nil {
			if n, _ := res.RowsAffected(); n != 1 {
				err = errConflict
			}
		}
		respond(w, true, err)
	}))
	mux.HandleFunc("GET /api/tokens", s.admin(func(w http.ResponseWriter, r *http.Request) { v, err := s.tokens(r.Context()); respond(w, v, err) }))
	mux.HandleFunc("POST /api/tokens", s.admin(func(w http.ResponseWriter, r *http.Request) {
		var t Token
		if !decode(w, r, &t) {
			return
		}
		v, err := s.issue(r.Context(), t)
		respond(w, v, err)
	}))
	mux.HandleFunc("DELETE /api/tokens/{id}", s.admin(func(w http.ResponseWriter, r *http.Request) {
		_, err := s.store.ExecContext(r.Context(), "UPDATE gate_tokens SET revoked=NOW() WHERE id=? AND revoked IS NULL", r.PathValue("id"))
		respond(w, true, err)
	}))
	const base = "/api/apps/{code}/upstreams/{key}"
	for _, pattern := range []string{"GET " + base, "POST " + base + "/drain", "POST " + base + "/online"} {
		mux.HandleFunc(pattern, s.deploy)
	}
	mux.Handle("/mcp", s.mcpHandler())
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		protected.ServeHTTP(w, r)
	})
}
func (s *Service) deploy(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		s.admin(func(w http.ResponseWriter, r *http.Request) { s.deployment(w, r, Admin) })(w, r)
		return
	}
	g, err := s.authorize(r, "deploy")
	if err != nil {
		deny(w)
		return
	}
	s.deployment(w, r, g)
}
func (s *Service) deployment(w http.ResponseWriter, r *http.Request, g Grant) {
	code, key := r.PathValue("code"), r.PathValue("key")
	if r.Method == "GET" || r.Method == "HEAD" {
		x, err := s.Snapshot(r.Context())
		if err != nil {
			respond(w, nil, err)
			return
		}
		for _, a := range x.Apps {
			if a.Code == code && g.allows(a.ID) {
				for _, u := range a.Upstreams {
					if u.Code == key {
						respond(w, x.Status[u.ID], nil)
						return
					}
				}
			}
		}
		respond(w, nil, errNotFound)
		return
	}
	var req struct {
		Drain int64 `json:"drainVersion"`
	}
	if strings.HasSuffix(r.URL.Path, "/online") {
		if !decode(w, r, &req) {
			return
		}
		if req.Drain <= 0 {
			http.Error(w, "需要 drainVersion", 400)
			return
		}
	}
	op, err := s.Schedule(r.Context(), code, key, req.Drain, g)
	result := map[string]int64{"operationVersion": op}
	if req.Drain == 0 {
		result["drainVersion"] = op
	}
	respond(w, result, err)
}

func (s *Service) traffic(w http.ResponseWriter, r *http.Request) {
	v, queryErr := url.ParseQuery(r.URL.RawQuery)
	q := trafficQuery{AppID: v.Get("appId"), RuleID: v.Get("ruleId"), Search: v.Get("search"), Page: 1, Size: 20}
	from, e1 := strconv.ParseInt(v.Get("from"), 10, 64)
	to, e2 := strconv.ParseInt(v.Get("to"), 10, 64)
	q.From, q.To = from, to
	var pageErr error
	if v.Has("page") {
		q.Page, pageErr = strconv.Atoi(v.Get("page"))
	}
	if v.Has("size") {
		q.Size, _ = strconv.Atoi(v.Get("size"))
	}
	if queryErr != nil || pageErr != nil || e1 != nil || e2 != nil || from%3600 != 0 || to%3600 != 0 || from >= to ||
		q.RuleID != "" && q.AppID == "" || q.Search != "" && q.RuleID == "" ||
		q.Page < 1 || q.Size < 1 || q.Size > 100 || q.Page-1 > math.MaxInt/q.Size {
		http.Error(w, "统计查询参数错误", http.StatusBadRequest)
		return
	}
	result, err := s.store.traffic(r.Context(), q)
	respond(w, result, err)
}
