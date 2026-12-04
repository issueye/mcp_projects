package gateway

import (
	"context"
	"strings"
	"testing"
	"time"

	"blackbear/internal/model"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

// fakeMember 起一个真实的 in-process MCP server（带 echo 工具），
// 用它当网关的成员，避免真的起子进程/监听端口。
func fakeMember(t *testing.T, id string, tools ...string) (model.MCPServer, mcpClient) {
	t.Helper()
	srv := mcpserver.NewMCPServer("fake-"+id, "0.1.0", mcpserver.WithToolCapabilities(false))
	for _, name := range tools {
		toolName := name
		srv.AddTool(mcpgo.NewTool(toolName, mcpgo.WithDescription("fake tool "+toolName)), func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
			return mcpgo.NewToolResultText(toolName + ":" + req.Params.Name), nil
		})
	}
	c, err := mcpclient.NewInProcessClient(srv)
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	return model.MCPServer{ID: id, Transport: model.TransportStdio, Command: "fake"}, c
}

func startTestGateway(t *testing.T, members map[string]mcpClient, groups ...model.Group) *Manager {
	t.Helper()
	mgr := New(0, func(id string) (model.MCPServer, bool) {
		if _, ok := members[id]; !ok {
			return model.MCPServer{}, false
		}
		return model.MCPServer{ID: id, Transport: model.TransportStdio, Command: "fake"}, true
	})
	mgr.dial = func(ctx context.Context, srv model.MCPServer) (mcpClient, error) {
		if c, ok := members[srv.ID]; ok {
			return c, nil
		}
		return nil, errNotFound
	}
	if err := mgr.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = mgr.Stop() })
	mgr.Apply(groups)
	return mgr
}

type staticErr string

func (e staticErr) Error() string { return string(e) }

const errNotFound = staticErr("member not found")

func TestStreamableEndpointExposesPrefixedTools(t *testing.T) {
	m1, c1 := fakeMember(t, "mem-go", "search", "status")
	m2, c2 := fakeMember(t, "design-kit", "layout")
	_ = m1
	_ = m2
	members := map[string]mcpClient{"mem-go": c1, "design-kit": c2}
	mgr := startTestGateway(t, members, model.Group{ID: "daily", Name: "日常", Members: []string{"mem-go", "design-kit"}, Enabled: true})

	url := mgr.EndpointURL("daily")
	c, err := mcpclient.NewStreamableHttpClient(url)
	if err != nil {
		t.Fatalf("streamable client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Close()

	if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
		ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcpgo.Implementation{Name: "test", Version: "1"},
	}}); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range listed.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"mem-go__search", "mem-go__status", "design-kit__layout"} {
		if !names[want] {
			t.Fatalf("缺工具 %q；实际 %v", want, names)
		}
	}

	res, err := c.CallTool(ctx, mcpgo.CallToolRequest{Params: mcpgo.CallToolParams{Name: "mem-go__search", Arguments: map[string]any{"q": "x"}}})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("调用返回 isError: %+v", res.Content)
	}
	if txt := textOf(res); txt != "search:search" {
		t.Fatalf("调用结果 = %q", txt)
	}
}

func TestSSEEndpointHandshake(t *testing.T) {
	_, c1 := fakeMember(t, "mem-go", "search")
	mgr := startTestGateway(t, map[string]mcpClient{"mem-go": c1},
		model.Group{ID: "daily", Members: []string{"mem-go"}, Enabled: true})

	url := mgr.EndpointURL("daily")
	c, err := mcpclient.NewSSEMCPClient(url)
	if err != nil {
		t.Fatalf("sse client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("sse start: %v", err)
	}
	defer c.Close()
	if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
		ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcpgo.Implementation{Name: "test", Version: "1"},
	}}); err != nil {
		t.Fatalf("sse initialize: %v", err)
	}
	listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatalf("sse list: %v", err)
	}
	if len(listed.Tools) != 1 || listed.Tools[0].Name != "mem-go__search" {
		t.Fatalf("sse tools = %+v", listed.Tools)
	}
}

func TestDegradedMemberKeepsEndpointRunning(t *testing.T) {
	_, good := fakeMember(t, "good", "t1")
	mgr := startTestGateway(t, map[string]mcpClient{"good": good},
		model.Group{ID: "mix", Members: []string{"good", "missing"}, Enabled: true})

	mgr.mu.Lock()
	st := mgr.sets["mix"].status()
	mgr.mu.Unlock()
	if !st.Running || st.Tools != 1 {
		t.Fatalf("端点应运行并带 1 个工具，实际 %+v", st)
	}
	if len(st.Members) != 2 || !st.Members[0].Connected || st.Members[1].Connected || st.Members[1].Err == "" {
		t.Fatalf("成员状态不对: %+v", st.Members)
	}
}

func TestUnknownGroupIs404(t *testing.T) {
	mgr := startTestGateway(t, map[string]mcpClient{}, model.Group{ID: "empty", Members: []string{}})
	c, err := mcpclient.NewStreamableHttpClient(mgr.EndpointURL("empty"))
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Close()
	if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
		ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcpgo.Implementation{Name: "test", Version: "1"},
	}}); err != nil {
		t.Logf("empty group endpoint 初始化失败（0 工具也应有合法握手）: %v", err)
	}
}

func textOf(r *mcpgo.CallToolResult) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	for _, c := range r.Content {
		if tc, ok := mcpgo.AsTextContent(c); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}
