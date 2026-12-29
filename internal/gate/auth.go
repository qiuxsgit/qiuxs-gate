package gate

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/bcrypt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type Token struct {
	ID, Name, Suffix, Created, Last, Revoked string
	Grant
}
type Issued struct{ ID, Secret string }

func (s *Service) Bootstrap(ctx context.Context, password string) error {
	var n int
	if err := s.store.QueryRowContext(ctx, "SELECT COUNT(*) FROM gate_admin").Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	if utf8.RuneCountInString(password) < 9 || len(password) > 72 {
		return errors.New("首次启动的 GATE_ADMIN_PASSWORD 至少需要 9 个字符，且不超过 72 字节")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.store.ExecContext(ctx, "INSERT IGNORE INTO gate_admin VALUES (1,?)", hash)
	return err
}
func digest(secret string) []byte { v := sha256.Sum256([]byte(secret)); return v[:] }

const cookieName = "gate_admin"

func (s *Service) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if !decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	var hash []byte
	if err := s.store.QueryRowContext(ctx, "SELECT password_hash FROM gate_admin WHERE id=1").Scan(&hash); err != nil || bcrypt.CompareHashAndPassword(hash, []byte(in.Password)) != nil {
		deny(w)
		return
	}
	secret := rand.Text()
	_, _ = s.store.ExecContext(ctx, "DELETE FROM gate_sessions WHERE expires<=NOW()")
	_, err := s.store.ExecContext(ctx, "INSERT INTO gate_sessions VALUES (?,NOW()+INTERVAL 12 HOUR)", digest(secret))
	if err != nil {
		respond(w, nil, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api/", Value: secret, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", MaxAge: 43200})
	respond(w, true, nil)
}
func (s *Service) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil {
			deny(w)
			return
		}
		var valid int
		if s.store.QueryRowContext(r.Context(), "SELECT 1 FROM gate_sessions WHERE digest=? AND expires>NOW()", digest(c.Value)).Scan(&valid) != nil {
			deny(w)
			return
		}
		h(w, r)
	}
}
func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Cookie(cookieName)
	_, err := s.store.ExecContext(r.Context(), "DELETE FROM gate_sessions WHERE digest=?", digest(c.Value))
	http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/api/", MaxAge: -1, Expires: time.Unix(1, 0), HttpOnly: true})
	respond(w, true, err)
}

func (s *Service) issue(ctx context.Context, t Token) (Issued, error) {
	if strings.TrimSpace(t.Name) == "" || len(t.Name) > 100 || t.Kind != "deploy" && t.Kind != "mcp" || t.Kind == "deploy" && (t.All || len(t.Apps) != 1) || t.All != (len(t.Apps) == 0) {
		return Issued{}, errors.New("请检查令牌名称和授权范围")
	}
	state, err := s.Snapshot(ctx)
	if err != nil {
		return Issued{}, err
	}
	for _, id := range t.Apps {
		found := false
		for _, a := range state.Apps {
			if a.ID == id {
				found = true
				break
			}
		}
		if !found {
			return Issued{}, errNotFound
		}
	}
	out := Issued{ID: rand.Text(), Secret: "qg_" + t.Kind + "_" + rand.Text() + rand.Text()}
	b, err := json.Marshal(t.Grant)
	if err != nil {
		return Issued{}, err
	}
	_, err = s.store.ExecContext(ctx, "INSERT INTO gate_tokens(id,digest,kind,name,suffix,scope) VALUES(?,?,?,?,?,?)", out.ID, digest(out.Secret), t.Kind, t.Name, out.Secret[len(out.Secret)-6:], string(b))
	return out, err
}

func (s *Service) tokens(ctx context.Context) ([]Token, error) {
	rows, err := s.store.QueryContext(ctx, `SELECT id,name,suffix,scope,CAST(created AS CHAR),IFNULL(CAST(last_used AS CHAR),''),IFNULL(CAST(revoked AS CHAR),'') FROM gate_tokens ORDER BY created DESC,id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Token{}
	for rows.Next() {
		var t Token
		var scope []byte
		if err = rows.Scan(&t.ID, &t.Name, &t.Suffix, &scope, &t.Created, &t.Last, &t.Revoked); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(scope, &t.Grant); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s *Service) authorize(r *http.Request, kind string) (Grant, error) {
	var g Grant
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || v == "" {
		return g, errForbidden
	}
	hash := digest(v)
	var data []byte
	err := s.store.QueryRowContext(r.Context(), "SELECT scope FROM gate_tokens WHERE digest=? AND kind=? AND revoked IS NULL", hash, kind).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return g, errForbidden
	}
	if err != nil {
		return g, err
	}
	if err = json.Unmarshal(data, &g); err != nil {
		return g, err
	}
	_, err = s.store.ExecContext(r.Context(), "UPDATE gate_tokens SET last_used=NOW() WHERE digest=? AND revoked IS NULL", hash)
	return g, err
}
