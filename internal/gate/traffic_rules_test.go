package gate

import (
	"strings"
	"testing"
)

func TestTrafficRule(t *testing.T) {
	a := sample("http://one")
	if _, ok := a.trafficRule("/api"); ok {
		t.Fatal("matched without rules")
	}
	a.TrafficRules = []TrafficRule{
		{Name: "用户", Mode: "prefix", Path: "/api/user/", Enabled: true},
		{Name: "接口", Mode: "prefix", Path: "/api", Enabled: true},
		{Name: "用户首页", Mode: "exact", Path: "/api/user", Enabled: true},
		{Name: "详情", Mode: "exact", Path: "/api/user/info"},
		{Name: "尾斜线", Mode: "exact", Path: "/api/user/", Enabled: true},
	}
	if err := Validate(&Config{Apps: []App{a}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{
		{"/api/user", "用户首页"},
		{"/api/user/", "尾斜线"},
		{"/api/user/info", "用户"},
		{"/api/users", "接口"},
		{"/api/User", "接口"},
		{"/API/user", ""},
	} {
		r, ok := a.trafficRule(tc.path)
		if ok != (tc.want != "") || r.Name != tc.want {
			t.Errorf("%s: got %q, %t, want %q", tc.path, r.Name, ok, tc.want)
		}
	}
}

func TestTrafficRuleValidation(t *testing.T) {
	a := sample("http://one")
	for _, tc := range []struct{ name, mode, path string }{
		{" ", "prefix", "/"},
		{" 其他 ", "prefix", "/"},
		{strings.Repeat("字", 101), "exact", "/"},
		{" 用户 ", "exact", "/"},
		{"重复", "prefix", "/api/user/"},
		{"方式", "glob", "/"},
		{"路径", "prefix", "/api//"},
		{"查询", "exact", "/api?q=1"},
	} {
		a.TrafficRules = []TrafficRule{
			{Name: "用户", Mode: "prefix", Path: "/api/user", Enabled: true},
			{Name: tc.name, Mode: tc.mode, Path: tc.path},
		}
		if Validate(&Config{Apps: []App{a}}) == nil {
			t.Errorf("accepted invalid rule %+v", tc)
		}
	}
}
