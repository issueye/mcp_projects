//go:build windows

package mcp

import (
	"crypto/subtle"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/server"
)

// NewHTTPHandler returns the stateless Streamable HTTP handler: /mcp for MCP and
// /healthz for a liveness probe. 与 browser-use 的签名一致（接收 *server.MCPServer），
// 两个模块的 http.go 因此只差 healthz 里的应用名与鉴权开关。
func NewHTTPHandler(s *server.MCPServer) http.Handler {
	streamable := server.NewStreamableHTTPServer(s,
		server.WithEndpointPath("/mcp"),
		server.WithStateLess(true),
	)
	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"app":"computer-use","transport":"mcp-http"}`))
	})
	return mux
}

// withToken protects /mcp when a token is configured, exactly as browser-use
// does; /healthz stays open so process supervisors can probe without a secret.
// computer-use 默认不启用（本机回环、且 ada-go 的 mcp-client 配置按无鉴权书写），
// 传 --mcp-token / COMPUTER_USE_MCP_TOKEN 才开启。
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
			w.Header().Set("WWW-Authenticate", `Bearer realm="computer-use-mcp"`)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"ok":false,"error":"missing or wrong token"}`))
			return
		}
		h.ServeHTTP(w, r)
	})
}

// HTTPHandler 保留方法形式：绑定本 Server 的工具表，内部复用 NewHTTPHandler。
func (s *Server) HTTPHandler() http.Handler { return NewHTTPHandler(NewServer(s)) }

// ServeHTTP serves Streamable HTTP on addr until the server stops. mcpToken
// 非空时保护 /mcp（见 withToken）。
func (s *Server) ServeHTTP(addr, mcpToken string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	handler := s.HTTPHandler()
	note := ""
	if mcpToken != "" {
		handler = withToken(handler, mcpToken)
		note = " (bearer token required)"
	}
	fmt.Fprintf(os.Stderr, "computer-use mcp http: http://%s/mcp%s\n", ln.Addr(), note)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}
