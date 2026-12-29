package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbedded(t *testing.T) {
	h := management(http.NotFoundHandler())
	for _, path := range []string{"/", "/api/state", "/mcp"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if path == "/" {
			if w.Code != 200 || !strings.Contains(w.Body.String(), "秋渡") {
				t.Fatal("admin not embedded")
			}
		} else if w.Code != 404 {
			t.Fatalf("%s %d", path, w.Code)
		}
	}
}
