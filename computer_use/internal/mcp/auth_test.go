//go:build windows

package mcp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestWithToken 钉住 MCP HTTP 的可选 Bearer 鉴权（与 browser-use 同源实现）：
// /mcp 必须带正确 token，/healthz 保持开放；token 为空时整条链路原样放行。
func TestWithToken(t *testing.T) {
	h := withToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), "secret")

	cases := []struct {
		path   string
		token  string
		status int
	}{
		{"/mcp", "", http.StatusUnauthorized},
		{"/mcp", "wrong", http.StatusUnauthorized},
		{"/mcp", "secret", http.StatusNoContent},
		{"/healthz", "", http.StatusNoContent},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodPost, c.path, nil)
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != c.status {
			t.Fatalf("%s token=%q status = %d, want %d", c.path, c.token, w.Code, c.status)
		}
	}

	// 未配置 token（默认）：不改变任何请求。
	open := withToken(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), "")
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	w := httptest.NewRecorder()
	open.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("空 token 应放行，status = %d", w.Code)
	}
}
