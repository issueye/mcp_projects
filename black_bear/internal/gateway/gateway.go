// Package gateway 把配置组暴露成一个可直接连的 MCP 端点：/mcp/{组名}。
//
// 每条组内成员都用 mcp-go 客户端真实连接（stdio 起子进程、http 建连接，
// 连接规则与 probe 共用同一套），启动时并发取回它们的 tools/list。端点本身
// 只注册三个元工具（mcp_tool_list / mcp_tool_info / mcp_tool_call），不把
// 成员的 N×M 个工具铺进 tools/list；调用按 server + tool 转发到对应成员。
// 一个组 = 一个 MCPServer + 两条传输：
//
//	POST/GET /mcp/{id}          Streamable HTTP（带 Mcp-Session-Id 的 GET 用于通知）
//	GET      /mcp/{id}          SSE 事件流（无会话头的 GET）
//	POST     /mcp/{id}/message  SSE 上行消息
//
// 成员连不上不阻塞端点：其余成员照常服务，状态里带每个成员的连接结果。
// 端点只服务本机：除了监听 127.0.0.1，入口还校验 Host 头（防 DNS rebinding）。
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/probe"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// 稳定错误码（给端点与 UI 用，不要改字面值）。
const (
	CodeGroupNotFound = "gateway.group_not_running"
	CodeMemberUnreach = "gateway.member_unreachable"
	CodeCallFailed    = "gateway.call_failed"
	// CodeHostForbidden：请求的 Host 头不是回环地址（见 localHost）。
	CodeHostForbidden = "gateway.host_forbidden"
)

// 缺省超时。
const (
	DefaultConnectTimeout = 20 * time.Second
	DefaultCallTimeout    = 60 * time.Second
)

// MemberState 是一个组内成员在端点里的运行状态。
type MemberState struct {
	ID        string `json:"id"`
	Connected bool   `json:"connected"`
	Tools     int    `json:"tools"`
	Err       string `json:"err,omitempty"`
}

// Status 是一个配置组的端点状态（给 GUI / 状态条用）。
//
// ErrText 是端点级的摘要：有成员没连上时说明几个，其余细节看 Members。
type Status struct {
	GroupID  string        `json:"groupId"`
	Name     string        `json:"name"`
	Running  bool          `json:"running"`
	Endpoint string        `json:"endpoint,omitempty"`
	Tools    int           `json:"tools"`
	Members  []MemberState `json:"members,omitempty"`
	ErrText  string        `json:"errText,omitempty"`
}

// mcpClient 是网关需要的最小客户端能力集，与 probe 共用同一个接口
// （测试可注入假实现）。
type mcpClient = probe.Client

type dialFunc func(ctx context.Context, srv model.MCPServer) (mcpClient, error)

// Manager 持有网关端口与所有组的端点。
type Manager struct {
	// mu 保护端点表与监听状态。
	mu sync.Mutex
	// applyMu 串行化 Apply。连接成员在 mu 之外进行且可能很慢：两次并发的
	// 收敛都会认为"这个组没在跑"而各起一份，先起的那份成员连接就泄漏了
	// （stdio 成员即孤儿进程）。它和 mu 分开，状态查询与端点请求不受影响。
	applyMu sync.Mutex
	port    int
	addr    string
	ln      net.Listener
	srv     *http.Server
	sets    map[string]*endpoint
	order   []string

	resolve func(id string) (model.MCPServer, bool)
	dial    dialFunc
	connect time.Duration
	call    time.Duration
}

// New 创建网关管理器。resolve 负责把成员 id 解析成 MCP 配置。
func New(port int, resolve func(id string) (model.MCPServer, bool)) *Manager {
	if port <= 0 || port > 65535 {
		port = config.DefaultGatewayPort
	}
	return &Manager{
		port:    port,
		sets:    map[string]*endpoint{},
		resolve: resolve,
		dial:    defaultDial,
		connect: DefaultConnectTimeout,
		call:    DefaultCallTimeout,
	}
}

// SetTimeouts 调整连接与调用超时（<=0 表示保持缺省）。
// connect 是"每个成员"的连接超时：成员并发连接，总耗时取最慢的那个。
func (m *Manager) SetTimeouts(connect, call time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if connect > 0 {
		m.connect = connect
	}
	if call > 0 {
		m.call = call
	}
}

// Start 监听 127.0.0.1:{port}。port 为 0 时用临时端口（测试用）。
func (m *Manager) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.srv != nil {
		return nil
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", m.port))
	if err != nil {
		return fmt.Errorf("gateway: 监听 127.0.0.1:%d 失败（端口可能被占用）: %w", m.port, err)
	}
	m.ln = ln
	m.addr = ln.Addr().String()
	m.srv = &http.Server{Handler: http.HandlerFunc(m.serveHTTP)}
	go func(srv *http.Server) { _ = srv.Serve(ln) }(m.srv)
	return nil
}

// Addr 返回实际监听地址（host:port）；未启动时为空。
func (m *Manager) Addr() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addr
}

// EndpointURL 返回某个组的完整端点 URL。
func (m *Manager) EndpointURL(groupID string) string {
	return "http://" + m.Addr() + "/mcp/" + groupID
}

// Stop 关闭 HTTP 监听与所有组成员连接。
func (m *Manager) Stop() error {
	m.mu.Lock()
	srv := m.srv
	ln := m.ln
	m.srv, m.ln, m.addr = nil, nil, ""
	m.mu.Unlock()

	for _, e := range m.takeAll() {
		e.close()
	}
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	if ln != nil {
		_ = ln.Close()
	}
	return nil
}

func (m *Manager) takeAll() []*endpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*endpoint, 0, len(m.sets))
	for id, e := range m.sets {
		out = append(out, e)
		delete(m.sets, id)
	}
	m.order = nil
	return out
}

// Apply 按最新的组列表收敛端点：未启用的组停掉；成员或成员配置变了的组重启。
// 返回所有组（含未运行）的状态。
//
// 两次 Apply 串行执行；起停本身都在状态锁之外做（连接成员可能耗时，
// 不能把状态查询与端点请求堵在锁里）。
func (m *Manager) Apply(groups []model.Group) []Status {
	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	// 解析成员配置要读库，放在状态锁外；它既用来连接，也用来判断成员是否变过。
	cfgs := make(map[string]model.MCPServer)
	for _, g := range groups {
		for _, member := range g.Members {
			key := strings.ToLower(member)
			if _, done := cfgs[key]; done {
				continue
			}
			if s, ok := m.resolve(member); ok {
				cfgs[key] = s
			}
		}
	}

	m.mu.Lock()
	if m.ln == nil {
		// 没在监听（未 Start 或已 Stop）：什么都不起，只汇报未运行。
		m.mu.Unlock()
		return notRunning(groups)
	}
	var toStop []*endpoint
	var toStart []model.Group
	for _, g := range groups {
		e, running := m.sets[g.ID]
		if !g.Enabled {
			if running {
				toStop = append(toStop, e)
				delete(m.sets, g.ID)
				m.removeOrder(g.ID)
			}
			continue
		}
		if running && e.upToDate(g.Members, cfgs) {
			continue
		}
		if running {
			toStop = append(toStop, e)
			delete(m.sets, g.ID)
			m.removeOrder(g.ID)
		}
		toStart = append(toStart, g)
	}
	seen := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		seen[strings.ToLower(g.ID)] = struct{}{}
	}
	for id, e := range m.sets {
		if _, ok := seen[strings.ToLower(id)]; !ok {
			toStop = append(toStop, e)
			delete(m.sets, id)
			m.removeOrder(id)
		}
	}
	m.mu.Unlock()

	for _, e := range toStop {
		e.close()
	}
	started := make(map[string]*endpoint, len(toStart))
	for _, g := range toStart {
		started[g.ID] = m.startGroup(g, cfgs)
	}

	m.mu.Lock()
	for id, e := range started {
		if m.ln == nil {
			// 连接成员期间网关被 Stop 了：这份端点已经没人服务，直接关掉，
			// 否则它的成员进程会随管理台一直挂到退出。
			e.close()
			continue
		}
		m.sets[id] = e
		m.addOrder(id)
	}
	out := make([]Status, 0, len(groups))
	for _, g := range groups {
		if e, ok := m.sets[g.ID]; ok {
			out = append(out, e.status())
		} else {
			out = append(out, Status{GroupID: g.ID, Name: g.Name, Running: false})
		}
	}
	m.mu.Unlock()
	return out
}

func notRunning(groups []model.Group) []Status {
	out := make([]Status, 0, len(groups))
	for _, g := range groups {
		out = append(out, Status{GroupID: g.ID, Name: g.Name, Running: false})
	}
	return out
}

func (m *Manager) addOrder(id string) {
	for _, v := range m.order {
		if v == id {
			return
		}
	}
	m.order = append(m.order, id)
}

func (m *Manager) removeOrder(id string) {
	for i, v := range m.order {
		if v == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			return
		}
	}
}

// Status 返回当前所有端点状态（管理台轮询用）。
func (m *Manager) Status() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.sets))
	for _, id := range m.order {
		if e, ok := m.sets[id]; ok {
			out = append(out, e.status())
		}
	}
	return out
}

// startGroup 建立组的 MCPServer、连上成员并挂上双传输。
// 它不会失败：成员连不上只记在该成员的状态里，端点照常建出来。
func (m *Manager) startGroup(g model.Group, cfgs map[string]model.MCPServer) *endpoint {
	m.mu.Lock()
	connectTO, callTO := m.connect, m.call
	m.mu.Unlock()

	base := "/mcp/" + g.ID
	srv := server.NewMCPServer("black-bear/"+g.ID, "0.2.0", server.WithToolCapabilities(true))

	e := &endpoint{
		group:  g,
		base:   base,
		srv:    srv,
		states: make([]MemberState, len(g.Members)),
		prints: make([]string, len(g.Members)),
		callTO: callTO,
	}
	e.registerMetaTools()

	// 成员并发连接：总耗时取决于最慢的那个，而不是全部相加。
	// 每个成员只写自己的下标，不需要额外加锁。
	conns := make([]*memberConn, len(g.Members))
	var wg sync.WaitGroup
	for i, member := range g.Members {
		wg.Add(1)
		go func(i int, member string) {
			defer wg.Done()
			conns[i], e.states[i] = m.connectMember(member, cfgs, connectTO)
		}(i, member)
	}
	wg.Wait()

	for i, member := range g.Members {
		e.prints[i] = memberFingerprint(strings.ToLower(member), cfgs)
		if c := conns[i]; c != nil {
			e.members = append(e.members, *c) // 保持组内顺序，mcp_tool_list 的输出才稳定
			e.toolCount += len(c.tools)
		}
	}
	switch failed := len(g.Members) - len(e.members); {
	case failed == 0:
	case failed == len(g.Members):
		e.errText = fmt.Sprintf("全部 %d 个成员都未连上", failed)
	default:
		e.errText = fmt.Sprintf("%d/%d 个成员未连上", failed, len(g.Members))
	}

	e.streamable = server.NewStreamableHTTPServer(srv, server.WithEndpointPath(base))
	e.sse = server.NewSSEServer(srv,
		server.WithStaticBasePath(base),
		server.WithSSEEndpoint(""),
		server.WithMessageEndpoint("/message"),
		server.WithUseFullURLForMessageEndpoint(false),
	)
	return e
}

// connectMember 连接一个成员并取回它的工具清单；连不上时返回 nil 与带原因的状态。
func (m *Manager) connectMember(member string, cfgs map[string]model.MCPServer, timeout time.Duration) (*memberConn, MemberState) {
	state := MemberState{ID: member}
	s, ok := cfgs[strings.ToLower(member)]
	if !ok {
		state.Err = "不在库里（先导入该 MCP）"
		return nil, state
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// 成员的错误文本可能带着它自己打印的 env 值，回传前打码。
	c, err := m.dial(ctx, s)
	if err != nil {
		state.Err = probe.RedactSecrets(err.Error(), s.Env)
		return nil, state
	}
	if c == nil {
		state.Err = "连接器没有返回客户端"
		return nil, state
	}
	fail := func(format string, args ...any) (*memberConn, MemberState) {
		_ = c.Close()
		state.Err = probe.RedactSecrets(fmt.Sprintf(format, args...), s.Env)
		return nil, state
	}

	if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
		ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcpgo.Implementation{Name: "black-bear-gateway", Version: "0.2.0"},
	}}); err != nil {
		return fail("初始化失败: %v", err)
	}
	listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		return fail("列出工具失败: %v", err)
	}

	state.Connected = true
	state.Tools = len(listed.Tools)
	return &memberConn{id: member, client: c, tools: listed.Tools}, state
}

// memberFingerprint 把成员配置压成可比对的字符串；不在库里的成员是空串。
//
// 同 id 改了 command / url / env 时指纹会变，Apply 据此重建端点；
// 只比成员 id 的话，端点会一直用旧连接，改了配置也不生效。
func memberFingerprint(key string, cfgs map[string]model.MCPServer) string {
	srv, ok := cfgs[key]
	if !ok {
		return ""
	}
	raw, err := json.Marshal(srv) // 运行时字段带 json:"-"，Env 的键会被排序，结果稳定
	if err != nil {
		return fmt.Sprintf("unmarshalable-%d", time.Now().UnixNano()) // 实际不会发生；真发生就当作"变了"
	}
	return string(raw)
}

// memberConn 是一个连上的成员：客户端 + 它的工具清单（元工具查询用）。
type memberConn struct {
	id     string
	client mcpClient
	tools  []mcpgo.Tool
}

// endpoint 是一个运行中的组端点。
type endpoint struct {
	group model.Group
	base  string
	srv   *server.MCPServer

	streamable *server.StreamableHTTPServer
	sse        *server.SSEServer

	states    []MemberState
	members   []memberConn
	toolCount int
	// prints 是启动时各成员的配置指纹（与 group.Members 同序）。
	prints  []string
	errText string

	callTO time.Duration
}

// upToDate 报告端点是否仍然对应这批成员（同样的成员、同样的配置）。
func (e *endpoint) upToDate(members []string, cfgs map[string]model.MCPServer) bool {
	if len(members) != len(e.prints) {
		return false
	}
	for i, member := range members {
		if e.prints[i] != memberFingerprint(strings.ToLower(member), cfgs) {
			return false
		}
	}
	return true
}

func (e *endpoint) close() {
	for _, m := range e.members {
		_ = m.client.Close()
	}
	// 刻意不清空 e.members：端点可能还有在途请求在读它，置 nil 会和它们竞争；
	// 客户端关闭后，后续调用自然会返回错误。
}

func (e *endpoint) status() Status {
	return Status{
		GroupID: e.group.ID, Name: e.group.Name, Running: true,
		Tools: e.toolCount, Members: append([]MemberState(nil), e.states...),
		ErrText: e.errText,
	}
}

// 网关对 agent 只暴露这三个元工具：先列、再看、最后调。
// 成员工具不逐个注册到端点，避免 N 个 server × M 个工具撑爆 tools/list。
const (
	ToolListName = "mcp_tool_list"
	ToolInfoName = "mcp_tool_info"
	ToolCallName = "mcp_tool_call"
)

// registerMetaTools 注册三个固定元工具。
func (e *endpoint) registerMetaTools() {
	listSchema := json.RawMessage(`{
  "type": "object",
  "properties": {
    "server": {"type": "string", "description": "只列这个成员（可选）"},
    "query":  {"type": "string", "description": "按工具名/描述过滤（可选）"}
  }
}`)
	infoSchema := json.RawMessage(`{
  "type": "object",
  "properties": {
    "server": {"type": "string", "description": "成员 id，如 mem-go"},
    "tool":   {"type": "string", "description": "该成员的工具名，如 search"}
  },
  "required": ["server", "tool"]
}`)
	callSchema := json.RawMessage(`{
  "type": "object",
  "properties": {
    "server":    {"type": "string", "description": "成员 id"},
    "tool":      {"type": "string", "description": "该成员的工具名"},
    "arguments": {"type": "object", "description": "工具参数对象（可选）"}
  },
  "required": ["server", "tool"]
}`)

	e.srv.AddTool(mcpgo.NewToolWithRawSchema(ToolListName,
		"列出本组所有成员的可调用工具（返回 server / tool / description）", listSchema), e.handleToolList)
	e.srv.AddTool(mcpgo.NewToolWithRawSchema(ToolInfoName,
		"查看某个成员工具的说明与 inputSchema", infoSchema), e.handleToolInfo)
	e.srv.AddTool(mcpgo.NewToolWithRawSchema(ToolCallName,
		"调用某个成员工具；arguments 按 mcp_tool_info 的 inputSchema 填",
		callSchema), e.handleToolCall)
}

type toolEntry struct {
	Server      string `json:"server"`
	Tool        string `json:"tool"`
	Description string `json:"description,omitempty"`
}

func (e *endpoint) handleToolList(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	serverID := strings.TrimSpace(req.GetString("server", ""))
	query := strings.ToLower(strings.TrimSpace(req.GetString("query", "")))

	entries := make([]toolEntry, 0, e.toolCount)
	for i := range e.members {
		m := &e.members[i]
		if serverID != "" && !strings.EqualFold(serverID, m.id) {
			continue
		}
		for _, t := range m.tools {
			if query != "" && !strings.Contains(strings.ToLower(t.Name+" "+t.Description), query) {
				continue
			}
			entries = append(entries, toolEntry{Server: m.id, Tool: t.Name, Description: t.Description})
		}
	}

	out := map[string]any{"count": len(entries), "tools": entries}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return mcpgo.NewToolResultError("序列化工具列表失败: " + err.Error()), nil
	}
	return mcpgo.NewToolResultText(string(raw)), nil
}

func (e *endpoint) handleToolInfo(_ context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	serverID, err := req.RequireString("server")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 server"), nil
	}
	tool, err := req.RequireString("tool")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 tool"), nil
	}

	member, ok := e.findMember(serverID)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: 没有成员 %q（先用 mcp_tool_list 看可用成员）", CodeMemberUnreach, serverID)), nil
	}
	t, ok := findTool(member, tool)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("成员 %q 没有工具 %q（先用 mcp_tool_list 查）", serverID, tool)), nil
	}

	schema := json.RawMessage(t.RawInputSchema)
	if len(schema) == 0 {
		if b, err := json.Marshal(t.InputSchema); err == nil {
			schema = b
		}
	}
	out := map[string]any{
		"server":      member.id,
		"tool":        t.Name,
		"description": t.Description,
		"inputSchema": schema,
	}
	raw, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return mcpgo.NewToolResultError("序列化工具信息失败: " + err.Error()), nil
	}
	return mcpgo.NewToolResultText(string(raw)), nil
}

func (e *endpoint) handleToolCall(ctx context.Context, req mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error) {
	serverID, err := req.RequireString("server")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 server"), nil
	}
	tool, err := req.RequireString("tool")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 tool"), nil
	}
	member, ok := e.findMember(serverID)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: 没有成员 %q", CodeMemberUnreach, serverID)), nil
	}
	// 工具名匹配不分大小写，但转发必须用成员自己报的规范名：
	// 成员通常是区分大小写的，把调用方写的 "Search" 原样传过去只会换来一句 unknown tool。
	t, ok := findTool(member, tool)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("成员 %q 没有工具 %q", serverID, tool)), nil
	}

	args := map[string]any{}
	if raw, ok := req.GetArguments()["arguments"]; ok && raw != nil {
		m, ok := raw.(map[string]any)
		if !ok {
			return mcpgo.NewToolResultError("arguments 必须是 JSON 对象"), nil
		}
		args = m
	}

	ctx, cancel := context.WithTimeout(ctx, e.callTO)
	defer cancel()
	res, err := member.client.CallTool(ctx, mcpgo.CallToolRequest{Params: mcpgo.CallToolParams{
		Name: t.Name, Arguments: args,
	}})
	if err != nil {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: %s 调用 %s 失败: %v", CodeCallFailed, member.id, t.Name, err)), nil
	}
	return res, nil
}

func (e *endpoint) findMember(id string) (*memberConn, bool) {
	for i := range e.members {
		if strings.EqualFold(e.members[i].id, id) {
			return &e.members[i], true
		}
	}
	return nil, false
}

func findTool(m *memberConn, name string) (mcpgo.Tool, bool) {
	for _, t := range m.tools {
		if strings.EqualFold(t.Name, name) {
			return t, true
		}
	}
	return mcpgo.Tool{}, false
}

// serveHTTP 按路径与方法分流到 SSE / Streamable。
func (e *endpoint) serveHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	base := e.base
	switch {
	case r.Method == http.MethodGet && p == base && r.Header.Get("Mcp-Session-Id") == "":
		e.sse.ServeHTTP(w, r)
	case r.Method == http.MethodGet && p == base+"/sse":
		// 兼容"baseURL + /sse"的 SSE 客户端；内部仍按 base 处理。
		r2 := r.Clone(r.Context())
		r2.URL.Path = base
		e.sse.ServeHTTP(w, r2)
	case r.Method == http.MethodPost && p == base+"/message":
		e.sse.ServeHTTP(w, r)
	default:
		e.streamable.ServeHTTP(w, r)
	}
}

// serveHTTP 是网关的总入口：校验 Host、解析 /mcp/{组}/... 并分派。
func (m *Manager) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if !localHost(r.Host) {
		writeJSONError(w, http.StatusForbidden, CodeHostForbidden, "只接受发往本机的请求（Host 须为 127.0.0.1 或 localhost）")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/mcp/")
	if path == r.URL.Path || path == "" {
		writeJSONError(w, http.StatusNotFound, "not_found", "路径应为 /mcp/{组名}")
		return
	}
	id, tail := path, ""
	if i := strings.IndexByte(path, '/'); i >= 0 {
		id, tail = path[:i], path[i:]
	}
	if tail != "" && tail != "/message" && tail != "/sse" {
		writeJSONError(w, http.StatusNotFound, "not_found", "未知路径")
		return
	}

	m.mu.Lock()
	e := m.sets[id]
	m.mu.Unlock()
	if e == nil {
		writeJSONError(w, http.StatusNotFound, CodeGroupNotFound, "该配置组端点未运行")
		return
	}
	e.serveHTTP(w, r)
}

// localHost 报告 Host 头是否指向本机。
//
// 网关只监听 127.0.0.1，本意是"只有本机能用"。但浏览器里的页面可以借 DNS
// rebinding 把自己的域名解析到 127.0.0.1：请求对它来说成了同源，能直接 POST
// 到这里经 mcp_tool_call 调用成员工具。这种请求的 Host 头是攻击者的域名而
// 不是回环地址，在入口拦掉即可。mcp-go v0.52.0 自身不做这项校验。
func localHost(host string) bool {
	h := host
	if p, _, err := net.SplitHostPort(host); err == nil {
		h = p
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func writeJSONError(w http.ResponseWriter, code int, errCode, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"error":   map[string]any{"code": -32000, "message": msg, "data": map[string]any{"code": errCode}},
		"id":      nil,
	})
}

// defaultDial 是生产连接器：复用 probe 的连接规则，并排空 stdio 成员的 stderr。
//
// 网关的成员连接是长驻的（探测用完即关，这里不是）。mcp-go 只建了 stderr
// 管道、自己并不读；没人读的话，成员往 stderr 写满管道缓冲（Windows 上只有
// 几 KB）之后就会卡在写日志上，表现为"端点还在、工具却再也不返回"。所以这里
// 起一个 goroutine 持续丢弃 stderr，客户端 Close 关掉管道后它随之退出。
func defaultDial(ctx context.Context, srv model.MCPServer) (mcpClient, error) {
	c, stderr, err := probe.DefaultDial(ctx, srv)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", CodeMemberUnreach, err)
	}
	if stderr != nil {
		go func() { _, _ = io.Copy(io.Discard, stderr) }()
	}
	return c, nil
}
