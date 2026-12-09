//go:build windows

package mcp

// 本文件是 MCP 服务端的装配：Instructions、工具注册循环、结果与错误的映射。
// 转发细节在 mcp.go（本地 HTTP API 的桥），传输在 http.go，与 browser-use 的
// server.go / mcp.go / http.go 一一对应。

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const instructions = "Controls a Windows desktop and draws a mask over it: screenshots return physical-pixel coordinates; actions take them. Call screen_info first, then screenshot with a grid, then click/type. Tools are annotated: the read-only ones (screen_info, screenshot, list_windows, mask_preview, list_macros, macro_script, wait) change nothing; the destructive ones inject input or overwrite the clipboard."

// Serve runs the MCP server over the given streams until the input ends.
func (s *Server) Serve(in io.Reader, out io.Writer) error {
	return server.NewStdioServer(NewServer(s)).Listen(context.Background(), in, out)
}

// NewServer registers every tool of the one shared table with the mcp-go server:
// the same raw JSON schema the HTTP API publishes, plus its MCP risk annotations.
func NewServer(s *Server) *server.MCPServer {
	srv := server.NewMCPServer("computer-use", s.version,
		server.WithInstructions(instructions),
		server.WithRecovery(),
		// 提示词是静态模板，从不变化，不需要 prompts/list_changed 通知。
		server.WithPromptCapabilities(false),
	)
	for _, tool := range toolList() {
		t := tool
		registerRawTool(srv, &t, func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			args, err := json.Marshal(req.Params.Arguments)
			if err != nil || len(args) == 0 || string(args) == "null" {
				args = []byte(`{}`)
			}
			res, err := s.callTool(ctx, t.Name, args)
			if err != nil {
				// 工具失败走 isError 内容（带稳定错误码与 hint），而不是协议错误，
				// 模型才能看到并自纠。
				return errorResult(err), nil
			}
			return res, nil
		})
	}
	registerPrompts(srv)
	return srv
}

// jsonResult 把 API 的 JSON 响应同时作为文本与 structuredContent 返回，与
// browser-use 的 dataResult 对齐：模型既能直接读文本，也能按字段取值。
func jsonResult(raw []byte) *mcpgo.CallToolResult {
	text := strings.TrimSpace(string(raw))
	if text == "" || text == "null" {
		return textResult("ok")
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) == nil && obj != nil {
		return mcpgo.NewToolResultStructured(obj, text)
	}
	return textResult(text)
}
