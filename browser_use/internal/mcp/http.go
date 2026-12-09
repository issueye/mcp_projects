package mcp

// 本文件是 MCP 的 HTTP 传输：无状态 Streamable HTTP + /healthz，可选 Bearer
// 鉴权。browser-use 与 computer-use 用同一套形状（NewHTTPHandler 接收
// *server.MCPServer），两个模块的 http.go 因此可以逐行对照。

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/mark3labs/mcp-go/server"
)

// NewHTTPHandler mounts the stateless Streamable HTTP transport and a health probe.
func NewHTTPHandler(s *server.MCPServer) http.Handler {
	streamable := server.NewStreamableHTTPServer(s,
		server.WithEndpointPath("/mcp"),
		server.WithStateLess(true),
	)
	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"app":"browser-use","transport":"mcp-http"}`))
	})
	return mux
}

// withToken protects /mcp when a token is configured. /healthz stays open so
// process supervisors can probe without a secret.
func withToken(h http.Handler, token string) http.Handler {
	if token == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			h.ServeHTTP(w, r)
			return
		}
		got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="browser-use-mcp"`)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing or wrong token"}`))
			return
		}
		h.ServeHTTP(w, r)
	})
}
