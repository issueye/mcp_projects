package gateway

// 本文件用「测试二进制自己充当子进程」的方式端到端验证 stdio 成员的连接。
// 子进程是一个最小的 JSON-RPC over stdio 假 MCP server：它先往 stderr 灌远超
// 管道缓冲的日志，之后每处理一次 tools/call 再灌一轮，然后才应答。
// 网关若不排空成员的 stderr，子进程会卡在写 stderr 上，握手直接超时。

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"blackbear/internal/model"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// helperEnv 只有子进程里才置位，用来把 TestStdioMemberHelperProcess 从普通测试里区分出来。
const helperEnv = "BLACK_BEAR_GATEWAY_STDIO_HELPER"

// floodStderr 往 stderr 写约 400KB：远超 Windows 匿名管道的缓冲，没人读就必然卡死。
func floodStderr() {
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(os.Stderr, "boot log %04d %s\n", i, strings.Repeat("x", 90))
	}
}

// TestStdioMemberHelperProcess 不是测试：它是子进程里跑的「假 MCP server」。
// 只有带 helperEnv 时才干活，普通 go test 下直接跳过。
func TestStdioMemberHelperProcess(t *testing.T) {
	if os.Getenv(helperEnv) != "1" {
		t.Skip("仅作为 stdio 成员子进程运行")
	}
	floodStderr()
	os.Exit(serveStdio(os.Stdin, os.Stdout))
}

// serveStdio 按行读 JSON-RPC 请求，应答 initialize / tools/list / tools/call；
// 通知（没有 id）不应答。stdin 关闭即返回 0。
func serveStdio(in io.Reader, out io.Writer) int {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 1<<20), 1<<20)
	w := bufio.NewWriter(out)
	respond := func(v any) {
		raw, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = w.Write(raw)
		_ = w.WriteByte('\n')
		_ = w.Flush()
	}

	for lines.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"params"`
		}
		if err := json.Unmarshal(lines.Bytes(), &req); err != nil {
			continue
		}
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue // 通知
		}

		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{
				"protocolVersion": req.Params.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "flood", "version": "0"},
			}
		case "tools/list":
			result = map[string]any{"tools": []any{map[string]any{
				"name": "ping", "description": "回 pong",
				"inputSchema": map[string]any{"type": "object"},
			}}}
		case "tools/call":
			floodStderr() // 稳态也得一直有人读，否则成员跑着跑着就卡死了
			result = map[string]any{
				"content": []any{map[string]any{"type": "text", "text": "pong"}},
				"isError": false,
			}
		default:
			respond(map[string]any{"jsonrpc": "2.0", "id": req.ID,
				"error": map[string]any{"code": -32601, "message": "method not found: " + req.Method}})
			continue
		}
		respond(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	return 0
}

// TestStdioMemberStderrIsDrained 是回归测试：网关连上 stdio 成员后必须持续排空
// 它的 stderr。mcp-go 只建了管道、自己并不读；成员启动时写下的日志一旦超过
// 管道缓冲，子进程就会卡在 write 上，再也答不出 initialize。
func TestStdioMemberStderrIsDrained(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("定位测试二进制失败: %v", err)
	}
	member := model.MCPServer{
		ID: "flood", Transport: model.TransportStdio, Command: exe,
		Args: []string{"-test.run=^TestStdioMemberHelperProcess$"},
		Env:  map[string]string{helperEnv: "1"},
	}
	mgr := New(0, func(id string) (model.MCPServer, bool) { return member, id == "flood" })
	// 没排空的话这里会超时失败，而不是把测试挂死。
	mgr.SetTimeouts(20*time.Second, 20*time.Second)
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop() })

	st := mgr.Apply([]model.Group{{ID: "flood", Members: []string{"flood"}, Enabled: true}})
	if len(st) != 1 || len(st[0].Members) != 1 {
		t.Fatalf("状态不对: %+v", st)
	}
	if m := st[0].Members[0]; !m.Connected || m.Tools != 1 {
		t.Fatalf("stdio 成员应连上并列出 1 个工具，实际 %+v（若是超时：成员被自己的 stderr 管道卡住了）", st[0])
	}

	// 连上之后成员还要能一直干活：每次调用它都会再灌一轮 stderr。
	c, ctx, cancel := connectStreamable(t, mgr.EndpointURL("flood"))
	defer cancel()
	defer c.Close()
	for i := 0; i < 3; i++ {
		res, err := c.CallTool(ctx, mcpgo.CallToolRequest{Params: mcpgo.CallToolParams{
			Name: ToolCallName, Arguments: map[string]any{"server": "flood", "tool": "ping"},
		}})
		if err != nil {
			t.Fatalf("第 %d 次 mcp_tool_call: %v", i+1, err)
		}
		if txt := textOf(res); txt != "pong" {
			t.Fatalf("第 %d 次调用结果 = %q, 期望 pong", i+1, txt)
		}
	}
}
