// Package gate manages application routing and upstream scheduling.
package gate

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

type Config struct {
	Version int64
	Apps    []App
}
type App struct {
	Revision           int64
	ID, Code, Name     string
	Enabled            bool
	Allowed            []string
	Routes             []Route
	Upstreams          []Upstream
	TrafficRules       []TrafficRule `json:",omitzero"`
	Failures, Cooldown int
	NoRetry            bool
}
type TrafficRule struct {
	ID, Name, Mode, Path string
	Enabled              bool
}
type Route struct {
	Domain, Path, Header, Value string
	Strip, Enabled              bool
}
type Upstream struct {
	ID, Code, URL string
	Op, Drain     int64
	Reserved      []string `json:",omitempty"`
}

var codePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var headerPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func endpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || strings.ContainsAny(raw, "?#") || u.Path != "" && u.Path != "/" || u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("请填写 HTTP(S) 上游地址，仅包含主机和端口")
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", errors.New("无效的上游端口")
	}
	if strings.Contains(u.Hostname(), "..") || strings.HasPrefix(u.Hostname(), ".") || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("无效的上游主机或端口")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), nil
}

func prefix(p, base string) bool {
	return base == "" || base == "/" || p == base || strings.HasPrefix(p, base+"/")
}
func validPath(s string) bool {
	return strings.HasPrefix(s, "/") && !strings.ContainsAny(s, "\\%\x00?#") && !strings.Contains(s, "//") && (s == "/" || path.Clean(s) == strings.TrimSuffix(s, "/"))
}

func (r TrafficRule) matchPath() string {
	if r.Mode == "prefix" && r.Path != "/" {
		return strings.TrimSuffix(r.Path, "/")
	}
	return r.Path
}

func (a App) validateTrafficRules() error {
	names := map[string]bool{"其他": true}
	seen := map[[2]string]bool{}
	for i := range a.TrafficRules {
		r := &a.TrafficRules[i]
		r.Name = strings.TrimSpace(r.Name)
		if r.Name == "" || utf8.RuneCountInString(r.Name) > 100 || names[r.Name] {
			return fmt.Errorf("第 %d 条监控规则名称须为 1 至 100 字符，不能重复或使用“其他”", i+1)
		}
		names[r.Name] = true
		if (r.Mode != "exact" && r.Mode != "prefix") || !validPath(r.Path) {
			return fmt.Errorf("第 %d 条监控规则匹配方式或路径无效", i+1)
		}
		r.Path = r.matchPath()
		key := [2]string{r.Mode, r.Path}
		if seen[key] {
			return fmt.Errorf("第 %d 条监控规则匹配方式和路径重复", i+1)
		}
		seen[key] = true
	}
	return nil
}

func (a App) trafficRule(path string) (TrafficRule, bool) {
	var best TrafficRule
	for _, r := range a.TrafficRules {
		if !r.Enabled {
			continue
		}
		if r.Mode == "exact" && r.Path == path {
			return r, true
		}
		if r.Mode == "prefix" && len(r.Path) > len(best.Path) && prefix(path, r.Path) {
			best = r
		}
	}
	return best, best.Enabled
}

func overlap(a, b Route) bool {
	if a.Domain != "" && b.Domain != "" && a.Domain != b.Domain {
		return false
	}
	if a.Header != "" && a.Header == b.Header && a.Value != b.Value {
		return false
	}
	return prefix(a.Path, b.Path) || prefix(b.Path, a.Path)
}
func (r Route) rank() int {
	n := len(r.Path)
	if r.Header != "" {
		n += 1 << 30
	}
	if r.Domain != "" {
		n += 1 << 31
	}
	return n
}

// Validate runs inside the configuration transaction, including disabled rules.
func Validate(c *Config) error { return validateConfig(c, "") }
func validateConfig(c *Config, edited string) error {
	codes := map[string]bool{}
	addresses := map[string]bool{}
	type owner struct {
		index, row int
		rule       Route
	}
	var seen []owner
	for i := range c.Apps {
		a := &c.Apps[i]
		if !codePattern.MatchString(a.Code) || strings.TrimSpace(a.Name) == "" || codes[a.Code] {
			return errors.New("应用名称不能为空，编码需唯一且仅含字母、数字、短横线或下划线")
		}
		codes[a.Code] = true
		if err := a.validateTrafficRules(); err != nil {
			return err
		}
		if a.Failures < 1 || a.Cooldown < 1 || a.Cooldown > 86400 {
			return errors.New("故障阈值须为正，冷却时间范围为 1 至 86400 秒")
		}
		for k, s := range a.Allowed {
			if !validPath(s) {
				return errors.New("路径白名单无效")
			}
			if s != "/" {
				a.Allowed[k] = strings.TrimSuffix(s, "/")
			}
		}
		names := map[string]bool{}
		online, enabled := false, false
		for _, u := range a.Upstreams {
			if !codePattern.MatchString(u.Code) || names[u.Code] {
				return errors.New("实例编码无效或重复")
			}
			names[u.Code] = true
			addr, err := endpoint(u.URL)
			if err != nil {
				return err
			}
			if addresses[addr] {
				return errors.New("上游主机和端口已被占用")
			}
			addresses[addr] = true
			for _, held := range u.Reserved {
				if addresses[held] {
					return errors.New("地址已被摘除中的实例保留")
				}
				addresses[held] = true
			}
			online = online || u.Drain == 0
		}
		for j := range a.Routes {
			r := &a.Routes[j]
			r.Domain = strings.ToLower(strings.TrimSpace(r.Domain))
			if strings.HasPrefix(r.Domain, ".") || strings.Contains(r.Domain, "..") {
				return fmt.Errorf("第 %d 条路由域名无效", j+1)
			}
			r.Domain = strings.TrimSuffix(r.Domain, ".")
			r.Header = http.CanonicalHeaderKey(strings.TrimSpace(r.Header))
			if (r.Header == "") != (r.Value == "") || r.Header != "" && !headerPattern.MatchString(r.Header) || r.Domain == "" && r.Path == "" && r.Header == "" || strings.ContainsAny(r.Domain, " /:*?#") || r.Path != "" && !validPath(r.Path) || r.Path == "" && r.Strip || strings.ContainsAny(r.Value, "\r\n,") {
				return fmt.Errorf("第 %d 条路由条件无效", j+1)
			}
			if r.Path != "/" {
				r.Path = strings.TrimSuffix(r.Path, "/")
			}
			for _, o := range seen {
				if overlap(*r, o.rule) && (o.index != i || r.rank() == o.rule.rank()) {
					row := j + 1
					if o.index != i && edited != "" && c.Apps[o.index].ID == edited {
						row = o.row
					}
					return fmt.Errorf("应用配置存在路由冲突（规则 %d），请检查域名、路径和请求头", row)
				}
			}
			seen = append(seen, owner{i, j + 1, *r})
			enabled = enabled || r.Enabled
		}
		if a.Enabled && (!enabled || !online) {
			return errors.New("启用应用需要启用的路由和在线实例")
		}
	}
	return nil
}

func (c Config) match(r *http.Request) (App, string, int) {
	p := r.URL.Path
	if !validPath(p) || strings.Contains(strings.ToLower(r.URL.EscapedPath()), "%2f") {
		return App{}, "", 400
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	var best *Route
	var app App
	for _, a := range c.Apps {
		if !a.Enabled {
			continue
		}
		for i := range a.Routes {
			rule := &a.Routes[i]
			if !rule.Enabled || rule.Domain != "" && rule.Domain != host || !prefix(p, rule.Path) {
				continue
			}
			if rule.Header != "" {
				values := r.Header.Values(rule.Header)
				if len(values) > 1 || strings.Contains(r.Header.Get(rule.Header), ",") {
					return App{}, "", 400
				}
				if r.Header.Get(rule.Header) != rule.Value {
					continue
				}
			}
			if best == nil || rule.rank() > best.rank() {
				best = rule
				app = a
			}
		}
	}
	if best != nil {
		if best.Strip && best.Path != "/" {
			p = strings.TrimPrefix(p, best.Path)
			if p == "" {
				p = "/"
			}
		}
		for _, allowed := range app.Allowed {
			if prefix(p, allowed) {
				return app, p, 0
			}
		}
	}
	return App{}, "", 404
}
