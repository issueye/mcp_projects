package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestStdioEndToEnd 跑 SPEC 8.3 的字面形态:把真正的可执行文件编译出来,
// 以 `black-bear mcp` 启动,经 stdio 走一遍 Initialize → ListTools → CallTool。
//
// 与进程内客户端相比,它额外覆盖了 main.run 的参数分发、RunStdio 的 stdio
// 装配,以及"stdout 里混进日志就解析失败"这类真实故障。
// 需要 go 工具链;`go test -short` 下跳过,便于快速回归。
func TestStdioEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: 跳过需要编译子进程的端到端测试")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("找不到 go 工具链: %v", err)
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("定位模块根目录: %v", err)
	}

	exe := filepath.Join(t.TempDir(), "black-bear-e2e.exe")
	build := exec.Command("go", "build", "-trimpath", "-o", exe, "blackbear")
	build.Dir = root
	build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("编译 black-bear 失败: %v\n%s", err, out)
	}

	// 数据目录必须落在临时目录:测试不许污染用户真实的 ~/.adago/black_bear。
	dataDir := t.TempDir()
	c, err := mcpclient.NewStdioMCPClient(exe, []string{"BLACK_BEAR_DATA=" + dataDir}, "mcp")
	if err != nil {
		t.Fatalf("启动 stdio 客户端: %v", err)
	}
	defer func() { _ = c.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	init, err := c.Initialize(ctx, mcpgo.InitializeRequest{
		Params: mcpgo.InitializeParams{
			ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcpgo.Implementation{Name: "black-bear-e2e", Version: "0"},
		},
	})
	if err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	if init.ServerInfo.Name != serverName {
		t.Fatalf("serverInfo.name = %q, 期望 %q", init.ServerInfo.Name, serverName)
	}
	if init.ServerInfo.Version != ServerVersion {
		t.Fatalf("serverInfo.version = %q, 期望 %q", init.ServerInfo.Version, ServerVersion)
	}
	if init.Instructions == "" {
		t.Fatal("Initialize 应带 instructions(客户端通常把它放进系统提示词)")
	}

	listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listed.Tools) != len(wantTools) {
		t.Fatalf("工具数 = %d, 期望 %d", len(listed.Tools), len(wantTools))
	}
	got := map[string]bool{}
	for _, tool := range listed.Tools {
		got[tool.Name] = true
		if tool.Description == "" {
			t.Errorf("%s 没有 description", tool.Name)
		}
		if tool.InputSchema.Type != "object" {
			t.Errorf("%s 的 inputSchema.type = %q, 期望 object", tool.Name, tool.InputSchema.Type)
		}
		if tool.OutputSchema.Type != "object" {
			t.Errorf("%s 的 outputSchema.type = %q, 期望 object", tool.Name, tool.OutputSchema.Type)
		}
	}
	for _, name := range wantTools {
		if !got[name] {
			t.Errorf("缺少工具 %s", name)
		}
	}

	res, err := c.CallTool(ctx, mcpgo.CallToolRequest{
		Params: mcpgo.CallToolParams{Name: "bb_status"},
	})
	if err != nil {
		t.Fatalf("CallTool bb_status: %v", err)
	}
	if res.IsError {
		t.Fatalf("bb_status 返回 isError: %+v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Fatal("bb_status 应带 structuredContent")
	}
}
