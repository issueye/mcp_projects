package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestWithToken 钉住 MCP HTTP 的 Bearer 鉴权：/mcp 必须带正确 token，
// /healthz 保持开放（进程探活不需要密钥）。runHTTP 默认总会配置 token。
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
}

// TestPrepareHTTPToken 钉住 HTTP MCP 默认鉴权的三种入口：显式 token、自动生成
// 并落盘、以及显式 --no-auth。运行中的服务器只在最后一种情况下接受匿名请求。
func TestPrepareHTTPToken(t *testing.T) {
	token, generated, err := prepareHTTPToken("", false)
	if err != nil {
		t.Fatalf("generated token: %v", err)
	}
	if !generated || len(token) != 64 {
		t.Fatalf("generated token = %q generated=%v, want 64 chars and generated", token, generated)
	}

	explicit, generated, err := prepareHTTPToken("secret", false)
	if err != nil || explicit != "secret" || generated {
		t.Fatalf("explicit token = %q generated=%v err=%v", explicit, generated, err)
	}

	none, generated, err := prepareHTTPToken("", true)
	if err != nil || none != "" || generated {
		t.Fatalf("no-auth token = %q generated=%v err=%v", none, generated, err)
	}
}

// TestWriteHTTPRuntime 钉住客户端读取的 token 文件：url/port/token/pid 一致，
// 且写入采用临时文件 + rename，避免客户端读到半个 JSON。
func TestWriteHTTPRuntime(t *testing.T) {
	dir := t.TempDir()
	path, err := writeHTTPRuntime(dir, 8766, "tok")
	if err != nil {
		t.Fatalf("write runtime: %v", err)
	}
	if filepath.Base(path) != httpRuntimeFile {
		t.Fatalf("runtime path = %q, want %s", path, httpRuntimeFile)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read runtime: %v", err)
	}
	var info httpRuntime
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatalf("runtime JSON: %v", err)
	}
	if info.Token != "tok" || info.Port != 8766 || info.PID != os.Getpid() || info.URL != "http://127.0.0.1:8766/mcp" {
		t.Fatalf("runtime = %+v", info)
	}
}
