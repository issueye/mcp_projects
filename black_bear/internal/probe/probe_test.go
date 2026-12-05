package probe

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"blackbear/internal/model"
)

// echoIn 是假 server 上 echo 工具的入参。
type echoIn struct {
	Text string `json:"text" jsonschema:"要回显的文本"`
}

// echoOut 是 echo 工具的输出。
type echoOut struct {
	Echoed string `json:"echoed"`
}

// newFakeMCP 构造一个进程内 MCP server:
// 两个工具 —— echo(回显入参)与 boom(始终返回 isError)。
func newFakeMCP(t *testing.T) *server.MCPServer {
	t.Helper()
	srv := server.NewMCPServer("fake-server", "1.2.3",
		server.WithInstructions("这是单测用的假 MCP server。"),
		server.WithToolCapabilities(false),
	)

	echoTool := mcpgo.NewTool("echo",
		mcpgo.WithDescription("回显传入的文本,用于验证调用链路"),
		mcpgo.WithInputSchema[echoIn](),
		mcpgo.WithOutputSchema[echoOut](),
	)
	srv.AddTool(echoTool, func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		var in echoIn
		if err := req.BindArguments(&in); err != nil {
			return mcpgo.NewToolResultError("参数解析失败: " + err.Error()), nil
		}
		return mcpgo.NewToolResultText("echo: " + in.Text), nil
	})

	boomTool := mcpgo.NewTool("boom",
		mcpgo.WithDescription("永远失败的工具,用于验证 isError 透传"),
		mcpgo.WithInputSchema[struct{}](),
	)
	srv.AddTool(boomTool, func(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
		return mcpgo.NewToolResultError("[ERROR boom] 故意失败"), nil
	})

	return srv
}

// inProcessConnector 返回一个「连接进程内假 server」的 Connector。
// 这是单测里替代真实 stdio/HTTP 的关键替身。
func inProcessConnector(t *testing.T) Connector {
	t.Helper()
	fake := newFakeMCP(t)
	return func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		c, err := mcpclient.NewInProcessClient(fake)
		if err != nil {
			return nil, nil, err
		}
		if err := c.Start(ctx); err != nil {
			return nil, nil, err
		}
		return c, nil, nil
	}
}

func withConnector(t *testing.T, c Connector) {
	t.Helper()
	restore := setDialForTest(c)
	t.Cleanup(restore)
}

func stdioServer() model.MCPServer {
	return model.MCPServer{
		ID:        "fake",
		Transport: model.TransportStdio,
		Command:   "fake-cmd",
		Env:       map[string]string{"TOKEN": "super-secret-value"},
	}
}

// hasCode 报告结果里是否出现某个稳定错误码。
func hasCode(t *testing.T, err error, want string) {
	t.Helper()
	if got := CodeOf(err); got != want {
		t.Fatalf("错误码 = %q, 期望 %q (err=%v)", got, want, err)
	}
}

// TestProbeInitialize_WithFakeServer 验收②「Initialize」用例:
// 走进程内假 MCP server,断言握手结果被正确装配(serverInfo / protocolVersion)。
func TestProbeInitialize_WithFakeServer(t *testing.T) {
	withConnector(t, inProcessConnector(t))

	res, err := Probe(context.Background(), stdioServer(), 10*time.Second)
	if err != nil {
		t.Fatalf("探测应成功,得到错误: %v", err)
	}
	if !res.OK {
		t.Fatalf("OK 应为 true: %+v", res)
	}
	if res.ServerInfo.Name != "fake-server" {
		t.Fatalf("ServerInfo.Name = %q, 期望 fake-server", res.ServerInfo.Name)
	}
	if res.ServerInfo.Version != "1.2.3" {
		t.Fatalf("ServerInfo.Version = %q, 期望 1.2.3", res.ServerInfo.Version)
	}
	if res.ProtocolVersion == "" {
		t.Fatal("ProtocolVersion 不该为空")
	}
	if res.ErrText != "" {
		t.Fatalf("成功结果不该带 errText: %q", res.ErrText)
	}
}

// TestProbeListTools_WithFakeServer 验收②「ListTools」用例:
// 断言列出的工具名齐全,且 input schema 从 mcp-go 结构正确转成原始 JSON。
func TestProbeListTools_WithFakeServer(t *testing.T) {
	withConnector(t, inProcessConnector(t))

	res, err := Probe(context.Background(), stdioServer(), 10*time.Second)
	if err != nil {
		t.Fatalf("探测应成功: %v", err)
	}
	if len(res.Tools) != 2 {
		t.Fatalf("应列出 2 个工具,实际 %d: %+v", len(res.Tools), res.Tools)
	}
	if res.ToolCount() != 2 {
		t.Fatalf("ToolCount() = %d, 期望 2", res.ToolCount())
	}

	byName := map[string]ToolInfo{}
	for _, ti := range res.Tools {
		byName[ti.Name] = ti
	}
	echo, ok := byName["echo"]
	if !ok {
		t.Fatalf("缺少工具 echo,实际: %v", names(res.Tools))
	}
	if echo.Description == "" {
		t.Fatal("echo 的 description 不该为空")
	}

	// schema 必须是能解析的 map,且含 echo 的 text 字段。
	if len(echo.InputSchema) == 0 {
		t.Fatal("echo 的 InputSchema 为空")
	}
	if echo.InputSchema["type"] != "object" {
		t.Fatalf("inputSchema.type = %v, 期望 object", echo.InputSchema["type"])
	}
	props, ok := echo.InputSchema["properties"].(map[string]any)
	if !ok {
		t.Fatalf("inputSchema 应含 properties 对象,实际: %v", echo.InputSchema)
	}
	if _, ok := props["text"]; !ok {
		t.Fatalf("inputSchema 应含 text 属性,实际: %v", props)
	}

	// 无参工具的 schema 仍须是 object(不能是 null / 空)。
	boom := byName["boom"]
	if len(boom.InputSchema) == 0 {
		t.Fatalf("boom 的 InputSchema 不该为空: %v", boom.InputSchema)
	}
	if boom.InputSchema["type"] != "object" {
		t.Fatalf("boom 的 inputSchema.type = %v, 期望 object", boom.InputSchema["type"])
	}
}

// TestCallTool_WithFakeServer 验收②「CallTool」用例:
// 断言调用真正把参数送到了 server,并把文本结果拼回来。
func TestCallTool_WithFakeServer(t *testing.T) {
	withConnector(t, inProcessConnector(t))

	res, err := Call(context.Background(), stdioServer(), "echo", map[string]any{"text": "hello"}, 10*time.Second)
	if err != nil {
		t.Fatalf("调用应成功: %v", err)
	}
	if res.IsError {
		t.Fatalf("echo 不该失败: %+v", res)
	}
	if !strings.Contains(res.Text, "hello") {
		t.Fatalf("结果应回显 hello,实际 %q", res.Text)
	}
	if res.MS < 0 {
		t.Fatalf("MS 不该为负: %d", res.MS)
	}
}

// TestCallTool_IsErrorPassthrough 覆盖工具自身返回 isError 的情形:
// 不是连接失败,所以 err 为 nil,但 IsError 与文本要透传。
func TestCallTool_IsErrorPassthrough(t *testing.T) {
	withConnector(t, inProcessConnector(t))

	res, err := Call(context.Background(), stdioServer(), "boom", nil, 10*time.Second)
	if err != nil {
		t.Fatalf("boom 的业务失败不该变成连接错误: %v", err)
	}
	if !res.IsError {
		t.Fatal("boom 返回 isError,结果应如实透传")
	}
	if !strings.Contains(res.Text, "boom") {
		t.Fatalf("错误文本应透传,实际 %q", res.Text)
	}
}

// TestProbeEmptyToolName 覆盖参数校验:空工具名给 bad_request,不发起连接。
func TestCallTool_EmptyToolName(t *testing.T) {
	withConnector(t, func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		t.Fatal("空 tool 名不该发起连接")
		return nil, nil, nil
	})

	_, err := Call(context.Background(), stdioServer(), "  ", nil, 5*time.Second)
	if err == nil {
		t.Fatal("空 tool 名应报错")
	}
	hasCode(t, err, CodeBadRequest)
}

// TestProbeTimeoutReturnsErrText 验收②「超时返回 errText 而非 panic」:
// 注入一个会一直阻塞到 ctx 结束的假 client,断言结果为 timeout 且带 errText。
func TestProbeTimeoutReturnsErrText(t *testing.T) {
	withConnector(t, func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		return &blockingClient{}, nil, nil
	})

	start := time.Now()
	res, err := Probe(context.Background(), stdioServer(), 300*time.Millisecond)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("超时应当返回错误")
	}
	hasCode(t, err, CodeTimeout)
	if res.OK {
		t.Fatalf("超时结果 OK 应为 false: %+v", res)
	}
	if res.ErrText == "" {
		t.Fatal("超时结果必须带 errText")
	}
	if !strings.Contains(res.ErrText, "初始化失败") {
		t.Fatalf("errText 应说明失败阶段,实际 %q", res.ErrText)
	}
	// 必须在超时附近返回,而不是一直挂着。
	if elapsed > 3*time.Second {
		t.Fatalf("超时后应立即返回,实际耗时 %v", elapsed)
	}
	// 超时也要 Close(杀子进程路径)。
	if !blockingCloseCalled {
		t.Fatal("超时路径也必须 Close 客户端(否则 stdio 会留孤儿进程)")
	}
}

// blockingCloseCalled 记录 blockingClient 是否被 Close 过。
var blockingCloseCalled bool

// blockingClient 是永远等到 ctx 结束的假客户端,用于验证超时路径。
type blockingClient struct{}

func (b *blockingClient) Initialize(ctx context.Context, _ mcpgo.InitializeRequest) (*mcpgo.InitializeResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (b *blockingClient) ListTools(ctx context.Context, _ mcpgo.ListToolsRequest) (*mcpgo.ListToolsResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (b *blockingClient) CallTool(ctx context.Context, _ mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (b *blockingClient) Close() error {
	blockingCloseCalled = true
	return nil
}

// TestProbeClosesClientOnSuccess 覆盖成功路径也 Close(不留连接/进程)。
func TestProbeClosesClientOnSuccess(t *testing.T) {
	var closed atomic.Bool
	withConnector(t, func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		fake := newFakeMCP(t)
		c, err := mcpclient.NewInProcessClient(fake)
		if err != nil {
			return nil, nil, err
		}
		if err := c.Start(ctx); err != nil {
			return nil, nil, err
		}
		return &closeTracked{Client: c, closed: &closed}, nil, nil
	})

	if _, err := Probe(context.Background(), stdioServer(), 10*time.Second); err != nil {
		t.Fatalf("探测应成功: %v", err)
	}
	if !closed.Load() {
		t.Fatal("成功路径也必须 Close 客户端")
	}
}

// closeTracked 包一层,记录 Close 是否被调用。
type closeTracked struct {
	*mcpclient.Client
	closed *atomic.Bool
}

func (c *closeTracked) Close() error {
	c.closed.Store(true)
	return c.Client.Close()
}

// TestProbeValidationErrors 覆盖入参校验:坏 transport / stdio 缺 command / http 缺 url。
func TestProbeValidationErrors(t *testing.T) {
	withConnector(t, func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		t.Fatal("校验失败时不该发起连接")
		return nil, nil, nil
	})

	cases := []struct {
		name string
		srv  model.MCPServer
		code string
	}{
		{"非法 transport", model.MCPServer{ID: "x", Transport: "websocket"}, CodeNotSupported},
		{"stdio 缺 command", model.MCPServer{ID: "x", Transport: model.TransportStdio}, CodeBadRequest},
		{"http 缺 url", model.MCPServer{ID: "x", Transport: model.TransportHTTP}, CodeBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Probe(context.Background(), tc.srv, 5*time.Second)
			if err == nil {
				t.Fatal("应返回错误")
			}
			hasCode(t, err, tc.code)
			if res.OK {
				t.Fatalf("OK 应为 false: %+v", res)
			}
			if res.ErrText == "" {
				t.Fatal("errText 不该为空")
			}
		})
	}
}

// TestProbeErrorDoesNotLeakEnvValues 覆盖安全约束:
// 失败信息里不许出现 env 的**值**,只允许键名。
func TestProbeErrorDoesNotLeakEnvValues(t *testing.T) {
	withConnector(t, func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
		// 模拟「启动子进程失败」:错误文本里带上 cmd。
		return nil, nil, errors.New("启动子进程失败(command=" + srv.Command + ")")
	})

	srv := model.MCPServer{
		ID:        "with-secret",
		Transport: model.TransportStdio,
		Command:   "missing-cmd",
		Env:       map[string]string{"API_TOKEN": "sk-should-never-appear"},
	}

	res, err := Probe(context.Background(), srv, 5*time.Second)
	if err == nil {
		t.Fatal("连接失败应报错")
	}
	text := err.Error() + res.ErrText
	if strings.Contains(text, "sk-should-never-appear") {
		t.Fatalf("错误文本泄漏了 env 值: %s", text)
	}
	if strings.Contains(res.StderrTail, "sk-should-never-appear") {
		t.Fatalf("stderrTail 泄漏了 env 值: %s", res.StderrTail)
	}
}

// leakyClient 是一个会把 env 值回显进错误文本的假客户端,模拟
// 「server 启动时把整份配置(连 token)打印了出来」这种常见事故。
type leakyClient struct{ secret string }

func (c *leakyClient) Initialize(context.Context, mcpgo.InitializeRequest) (*mcpgo.InitializeResult, error) {
	return nil, errors.New("init failed, config API_TOKEN=" + c.secret)
}

func (c *leakyClient) ListTools(context.Context, mcpgo.ListToolsRequest) (*mcpgo.ListToolsResult, error) {
	return nil, nil
}

func (c *leakyClient) CallTool(context.Context, mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	return nil, nil
}

func (c *leakyClient) Close() error { return nil }

// TestProbeRedactsChildProcessOutput 覆盖安全约束里真正会漏的那条路:
// 错误文本与 stderr 尾部来自子进程,不受本工具控制,必须按 env 值打码。
// 上面那个用例的连接器直接失败、不带 stderr,对 stderrTail 的断言其实是空转。
func TestProbeRedactsChildProcessOutput(t *testing.T) {
	const secret = "sk-should-never-appear-leaky"
	srv := model.MCPServer{
		ID:        "with-secret",
		Transport: model.TransportStdio,
		Command:   "some-cmd",
		Env:       map[string]string{"API_TOKEN": secret},
	}
	withConnector(t, func(ctx context.Context, _ model.MCPServer) (Client, io.Reader, error) {
		return &leakyClient{secret: secret}, strings.NewReader("boot ok\nconfig API_TOKEN=" + secret + "\nready\n"), nil
	})

	res, err := Probe(context.Background(), srv, 5*time.Second)
	if err == nil {
		t.Fatal("初始化失败应报错")
	}
	for name, text := range map[string]string{
		"err.Error()":    err.Error(),
		"res.ErrText":    res.ErrText,
		"res.StderrTail": res.StderrTail,
	} {
		if strings.Contains(text, secret) {
			t.Fatalf("%s 泄漏了 env 值: %s", name, text)
		}
	}
	// 打码只抹掉机密本身,其余日志要留着,否则没法定位问题。
	if !strings.Contains(res.StderrTail, "ready") || !strings.Contains(res.StderrTail, "***") {
		t.Fatalf("stderrTail 应保留非机密内容并带 ***: %q", res.StderrTail)
	}

	// Call 走的是同一套失败路径,必须同样打码。
	callRes, err := Call(context.Background(), srv, "any", nil, 5*time.Second)
	if err == nil {
		t.Fatal("Call 初始化失败应报错")
	}
	if strings.Contains(err.Error(), secret) || strings.Contains(callRes.Text, secret) {
		t.Fatalf("Call 的错误文本泄漏了 env 值: %v", err)
	}
}

func TestRedactSecrets(t *testing.T) {
	env := map[string]string{
		"API_TOKEN":   "sk-live-abcdef123456",
		"DB_PASSWORD": "hunter2hunter2",
		"DEBUG":       "true",
		"PORT":        "8080",
	}
	cases := []struct{ name, in, want string }{
		{"长值被打码", "token=sk-live-abcdef123456 ok", "token=*** ok"},
		{"多个值都打码", "pw=hunter2hunter2 token=sk-live-abcdef123456", "pw=*** token=***"},
		{"短值不动(避免把普通日志搅乱)", `listen on 8080 debug=true`, `listen on 8080 debug=true`},
		{"没有命中则原样返回", "nothing secret here", "nothing secret here"},
	}
	for _, c := range cases {
		if got := RedactSecrets(c.in, env); got != c.want {
			t.Errorf("%s: RedactSecrets(%q) = %q, 期望 %q", c.name, c.in, got, c.want)
		}
	}

	// 一个值是另一个的前缀:长的先替换,否则短值会把长值截断成"***456"这种残片。
	nested := map[string]string{"A": "abcdefghijklmnop", "B": "abcdefgh"}
	if got := RedactSecrets("key=abcdefghijklmnop", nested); got != "key=***" {
		t.Errorf("前缀重叠时应整体打码,实际 %q", got)
	}

	if got := RedactSecrets("plain", nil); got != "plain" {
		t.Errorf("nil env 应原样返回,实际 %q", got)
	}
}

// TestEnvSliceAndKeys 覆盖 env 拼装与键名提取(键名排序、值不进键名)。
func TestEnvSliceAndKeys(t *testing.T) {
	env := map[string]string{"B": "2", "A": "1"}
	got := envSlice(env)
	if len(got) != 2 {
		t.Fatalf("应有 2 项,实际 %v", got)
	}
	// 按 key 排序: A 在前。
	if got[0] != "A=1" || got[1] != "B=2" {
		t.Fatalf("envSlice 未按 key 排序: %v", got)
	}

	if s := envSlice(nil); s != nil {
		t.Fatalf("空 env 应返回 nil,实际 %v", s)
	}

	keys := envKeys(env)
	if len(keys) != 2 || keys[0] != "A" || keys[1] != "B" {
		t.Fatalf("envKeys = %v", keys)
	}
}

// TestNormalizeURLAppendsMCP 覆盖「URL 缺省补 /mcp」。
func TestNormalizeURLAppendsMCP(t *testing.T) {
	cases := []struct{ in, want string }{
		{"http://127.0.0.1:8766", "http://127.0.0.1:8766/mcp"},
		{"http://127.0.0.1:8766/", "http://127.0.0.1:8766/mcp"},
		{"http://127.0.0.1:8766/mcp", "http://127.0.0.1:8766/mcp"},
		{"https://example.com/custom/path", "https://example.com/custom/path"},
	}
	for _, tc := range cases {
		got, err := normalizeURL(tc.in)
		if err != nil {
			t.Fatalf("normalizeURL(%q) 失败: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeURL(%q) = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

// TestNormalizeURLRejectsBad 覆盖非法 URL。
func TestNormalizeURLRejectsBad(t *testing.T) {
	for _, in := range []string{"", "   ", "not-a-url", "ftp://x/y", "://nohost"} {
		if _, err := normalizeURL(in); err == nil {
			t.Fatalf("normalizeURL(%q) 应报错", in)
		}
	}
}

// TestTransportInference 覆盖 transport 缺省推断:有 url 判 http,否则 stdio。
func TestTransportInference(t *testing.T) {
	if got := transportOf(model.MCPServer{URL: "http://x/mcp"}); got != model.TransportHTTP {
		t.Fatalf("有 url 时应推断为 http,实际 %q", got)
	}
	if got := transportOf(model.MCPServer{Command: "cmd"}); got != model.TransportStdio {
		t.Fatalf("有 command 时应推断为 stdio,实际 %q", got)
	}
	if got := transportOf(model.MCPServer{Transport: model.TransportSSE}); got != model.TransportSSE {
		t.Fatalf("显式 transport 应原样返回,实际 %q", got)
	}
}

// TestStderrTailerKeepsTail 覆盖 stderr 只保留尾部、并裁掉开头。
func TestStderrTailerKeepsTail(t *testing.T) {
	tail := startStderrTail(strings.NewReader("line1\nline2\nline3\n"), 8)
	got := tail.stop(time.Second)
	if len(got) > 8 {
		t.Fatalf("tail 长度 %d 超过上限 8: %q", len(got), got)
	}
	if !strings.HasSuffix(got, "line3") {
		t.Fatalf("应保留尾部内容,实际 %q", got)
	}

	// 空 stderr 不该 panic。
	empty := startStderrTail(strings.NewReader(""), 16)
	if s := empty.stop(time.Second); s != "" {
		t.Fatalf("空 stderr 应返回空串,实际 %q", s)
	}
}

func names(tools []ToolInfo) []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}
