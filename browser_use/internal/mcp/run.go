package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"browseruse/internal/config"

	"github.com/mark3labs/mcp-go/server"
)

// Run starts either stdio (default) or Streamable HTTP MCP.
func Run(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	httpMode := fs.Bool("http", false, "serve Streamable HTTP instead of stdio")
	port := fs.Int("port", 8766, "HTTP port")
	token := fs.String("token", os.Getenv("BROWSER_USE_MCP_TOKEN"), "require this bearer token for /mcp; generated and written to mcp-http.json when empty")
	noAuth := fs.Bool("no-auth", false, "serve HTTP MCP without bearer auth (loopback only; not recommended)")
	_ = fs.Parse(args)
	explicit := strings.TrimSpace(*token)
	if *httpMode || (fs.NArg() > 0 && fs.Arg(0) == "http") {
		if *noAuth && explicit != "" {
			fmt.Fprintln(os.Stderr, "browser-use mcp http: use either --token or --no-auth, not both")
			return 2
		}
		return runHTTP(*port, explicit, *noAuth)
	}
	return runStdio()
}

// httpRuntime is the file the HTTP MCP server writes so local clients can read
// the generated bearer token. It lives next to the app's runtime.json.
type httpRuntime struct {
	App       string    `json:"app"`
	URL       string    `json:"url"`
	Port      int       `json:"port"`
	Token     string    `json:"token"`
	PID       int       `json:"pid"`
	CreatedAt time.Time `json:"created_at"`
}

const httpRuntimeFile = "mcp-http.json"

func newMCPToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// prepareHTTPToken decides the bearer token of the HTTP transport. An explicit
// token wins and is not written to disk; otherwise a fresh token is generated
// for the caller to write once the listener knows its port. noAuth is an
// explicit opt-out and returns an empty token.
func prepareHTTPToken(explicit string, noAuth bool) (token string, generated bool, err error) {
	if noAuth {
		return "", false, nil
	}
	if explicit != "" {
		return explicit, false, nil
	}
	token, err = newMCPToken()
	return token, true, err
}

// writeHTTPRuntime writes dir/mcp-http.json atomically with owner-only
// permissions (advisory on Windows, where the per-user data directory is the
// boundary).
func writeHTTPRuntime(dir string, port int, token string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	info := httpRuntime{
		App:       "browser-use",
		URL:       fmt.Sprintf("http://127.0.0.1:%d/mcp", port),
		Port:      port,
		Token:     token,
		PID:       os.Getpid(),
		CreatedAt: time.Now().UTC(),
	}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, httpRuntimeFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return path, nil
}

// removeHTTPRuntime removes the token file only when it still holds token, so
// a newer server on another port is not disturbed.
func removeHTTPRuntime(path, token string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var info httpRuntime
	if err := json.Unmarshal(raw, &info); err != nil || info.Token != token {
		return
	}
	_ = os.Remove(path)
}

func runStdio() int {
	// stdio 的调用方是后台 agent：拉起应用时窗口默认隐藏，不在用户桌面上弹窗。
	svc := NewHiddenService()
	if err := server.NewStdioServer(NewServer(svc)).Listen(context.Background(), os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "browser-use mcp:", err)
		return 1
	}
	svc.Release()
	return 0
}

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

func runHTTP(port int, token string, noAuth bool) int {
	svc := NewService()
	handler := NewHTTPHandler(NewServer(svc))
	token, generated, err := prepareHTTPToken(token, noAuth)
	if err != nil {
		fmt.Fprintln(os.Stderr, "browser-use mcp http: token:", err)
		return 1
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "browser-use mcp http:", err)
		return 1
	}
	tokenPath := ""
	dir, dirErr := config.Dir()
	if !noAuth {
		handler = withToken(handler, token)
		if generated {
			if dirErr != nil {
				_ = ln.Close()
				fmt.Fprintln(os.Stderr, "browser-use mcp http: token file:", dirErr)
				return 1
			}
			actualPort := port
			if tcp, ok := ln.Addr().(*net.TCPAddr); ok {
				actualPort = tcp.Port
			}
			tokenPath, err = writeHTTPRuntime(dir, actualPort, token)
			if err != nil {
				_ = ln.Close()
				fmt.Fprintln(os.Stderr, "browser-use mcp http: token file:", err)
				return 1
			}
			defer removeHTTPRuntime(tokenPath, token)
		}
	}
	// An explicit token or --no-auth does not own mcp-http.json; clear a stale
	// file so the tray does not copy a previous process's token.
	if dirErr == nil && tokenPath == "" {
		_ = os.Remove(filepath.Join(dir, httpRuntimeFile))
	}

	switch {
	case noAuth:
		fmt.Fprintf(os.Stderr, "browser-use mcp http: http://%s/mcp (no auth; loopback only)\n", ln.Addr())
	case tokenPath != "":
		fmt.Fprintf(os.Stderr, "browser-use mcp http: http://%s/mcp (bearer token required; token in %s)\n", ln.Addr(), tokenPath)
	default:
		fmt.Fprintf(os.Stderr, "browser-use mcp http: http://%s/mcp (bearer token required)\n", ln.Addr())
	}
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		fmt.Fprintln(os.Stderr, "browser-use mcp http:", err)
		return 1
	}
	svc.Release()
	return 0
}
