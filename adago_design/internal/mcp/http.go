package mcp

import (
	"net/http"

	"github.com/mark3labs/mcp-go/server"
)

// NewHTTPHandler 把同一套工具挂成 Streamable HTTP 端点（供 serve 模式的
// <BaseURL>/mcp 使用，Agent 不必再 spawn stdio 子进程）。
//
// 与其它模块同一形状：入参是 *server.MCPServer（调用方只构造一次，工具状态
// 全在 Deps 的 Store/TaskQueue 里），/mcp 无状态、/healthz 开放探活。
// adago 额外 WithDisableStreaming(true)：统一走 JSON 响应，客户端两种格式都认，
// 也避免长连接一直占着原生窗口。
func NewHTTPHandler(srv *server.MCPServer) http.Handler {
	streamable := server.NewStreamableHTTPServer(srv,
		server.WithEndpointPath("/mcp"),
		server.WithStateLess(true),
		server.WithDisableStreaming(true),
	)
	mux := http.NewServeMux()
	mux.Handle("/mcp", streamable)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"app":"adago-design","transport":"mcp-http"}`))
	})
	return mux
}
