// Package gateway 把配置组暴露成一个可直接连的 MCP 端点：/mcp/{组名}。
//
// 每条组内成员都用 mcp-go 客户端真实连接（stdio 起子进程、http 建连接），
// 启动时聚合它的 tools/list，再注册到组自己的 MCPServer；tools/call 转发到
// 对应成员。一个组 = 一个 MCPServer + 两条传输：
//
//	POST/GET /mcp/{id}          Streamable HTTP（带 Mcp-Session-Id 的 GET 用于通知）
//	GET      /mcp/{id}          SSE 事件流（无会话头的 GET）
//	POST     /mcp/{id}/message  SSE 上行消息
//
// 工具公开名固定为 <成员 id>__<工具名>；冲突会整组成员拒绝（记 degraded）。
// 失败成员不阻塞其它成员：端点继续服务，状态里带 x/y 已连接。
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"blackbear/internal/model"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// 稳定错误码（给端点与 UI 用，不要改字面值）。
const (
	CodeGroupNotFound    = "gateway.group_not_running"
	CodeMemberUnreach    = "gateway.member_unreachable"
	CodeListFailed       = "gateway.list_failed"
	CodeCallFailed       = "gateway.call_failed"
	CodeToolNameConflict = "gateway.tool_name_conflict"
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
type Status struct {
	GroupID  string        `json:"groupId"`
	Name     string        `json:"name"`
	Running  bool          `json:"running"`
	Endpoint string        `json:"endpoint,omitempty"`
	Tools    int           `json:"tools"`
	Members  []MemberState `json:"members,omitempty"`
	ErrText  string        `json:"errText,omitempty"`
}

// mcpClient 是网关需要的最小客户端能力集（测试可注入假实现）。
type mcpClient interface {
	Initialize(ctx context.Context, request mcpgo.InitializeRequest) (*mcpgo.InitializeResult, error)
	ListTools(ctx context.Context, request mcpgo.ListToolsRequest) (*mcpgo.ListToolsResult, error)
	CallTool(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error)
	Close() error
}

type dialFunc func(ctx context.Context, srv model.MCPServer) (mcpClient, error)

// Manager 持有网关端口与所有组的端点。
type Manager struct {
	mu    sync.Mutex
	port  int
	addr  string
	ln    net.Listener
	srv   *http.Server
	sets  map[string]*endpoint
	order []string

	resolve func(id string) (model.MCPServer, bool)
	dial    dialFunc
	connect time.Duration
	call    time.Duration
}

// New 创建网关管理器。resolve 负责把成员 id 解析成 MCP 配置。
func New(port int, resolve func(id string) (model.MCPServer, bool)) *Manager {
	if port <= 0 || port > 65535 {
		port = 8790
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

// Addr 返回实际监听地址（host:port）。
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
	m.srv, m.ln = nil, nil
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

// Apply 按最新的组列表收敛端点：未启用的组停掉；启用且成员变化的组重启。
// 返回所有组（含未运行）的状态。
//
// 起停都在锁外做：连接成员可能耗时（stdio 起进程、HTTP 握手），
// 不能把状态查询与端点请求堵在锁里。
func (m *Manager) Apply(groups []model.Group) []Status {
	m.mu.Lock()
	var toStop []*endpoint
	var toStart []model.Group
	for _, g := range groups {
		e, running := m.sets[g.ID]
		if running && e.disabled {
			// 上次启动失败：视为未运行，下面会重试。
			e.close()
			delete(m.sets, g.ID)
			m.removeOrder(g.ID)
			running = false
		}
		if !g.Enabled {
			if running {
				toStop = append(toStop, e)
				delete(m.sets, g.ID)
				m.removeOrder(g.ID)
			}
			continue
		}
		if running && e.sameMembers(g.Members) {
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
	failed := make(map[string]string, len(toStart))
	for _, g := range toStart {
		e, err := m.startGroup(g)
		if err != nil {
			failed[g.ID] = err.Error()
			continue
		}
		started[g.ID] = e
	}

	m.mu.Lock()
	for id, e := range started {
		m.sets[id] = e
		m.addOrder(id)
	}
	for _, g := range toStart {
		if msg, bad := failed[g.ID]; bad {
			m.sets[g.ID] = &endpoint{group: g, startErr: msg, disabled: true}
			m.addOrder(g.ID)
		}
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

// startGroup 建立组的 MCPServer、聚合成员工具并挂上双传输。
func (m *Manager) startGroup(g model.Group) (*endpoint, error) {
	m.mu.Lock()
	connectTO, callTO := m.connect, m.call
	m.mu.Unlock()

	base := "/mcp/" + g.ID
	srv := server.NewMCPServer("black-bear/"+g.ID, "0.2.0", server.WithToolCapabilities(true))

	e := &endpoint{
		group:   g,
		base:    base,
		srv:     srv,
		states:  make([]MemberState, 0, len(g.Members)),
		members: make([]memberConn, 0, len(g.Members)),
		callTO:  callTO,
	}
	ctx, cancel := context.WithTimeout(context.Background(), connectTO*time.Duration(max(1, len(g.Members))))
	defer cancel()

	for _, member := range g.Members {
		state := MemberState{ID: member}
		s, ok := m.resolve(member)
		if !ok {
			state.Err = "不在库里（先导入该 MCP）"
			e.states = append(e.states, state)
			continue
		}
		c, err := m.dial(ctx, s)
		if err != nil {
			state.Err = err.Error()
			e.states = append(e.states, state)
			continue
		}
		if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{Params: mcpgo.InitializeParams{
			ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcpgo.Implementation{Name: "black-bear-gateway", Version: "0.2.0"},
		}}); err != nil {
			_ = c.Close()
			state.Err = "初始化失败: " + err.Error()
			e.states = append(e.states, state)
			continue
		}
		listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
		if err != nil {
			_ = c.Close()
			state.Err = "列出工具失败: " + err.Error()
			e.states = append(e.states, state)
			continue
		}

		// 端点不再逐个暴露成员工具，而是只提供三个元工具；
		// 这里把成员的工具清单存下来，供 mcp_tool_list / info / call 用。
		e.members = append(e.members, memberConn{id: member, client: c, tools: listed.Tools})
		e.toolCount += len(listed.Tools)
		state.Connected = true
		state.Tools = len(listed.Tools)
		e.states = append(e.states, state)
	}

	e.registerMetaTools()
	e.streamable = server.NewStreamableHTTPServer(srv, server.WithEndpointPath(base))
	e.sse = server.NewSSEServer(srv,
		server.WithStaticBasePath(base),
		server.WithSSEEndpoint(""),
		server.WithMessageEndpoint("/message"),
		server.WithUseFullURLForMessageEndpoint(false),
	)
	return e, nil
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

	callTO   time.Duration
	startErr string
	disabled bool
}

func (e *endpoint) sameMembers(members []string) bool {
	if len(members) != len(e.group.Members) {
		return false
	}
	for i := range members {
		if !strings.EqualFold(members[i], e.group.Members[i]) {
			return false
		}
	}
	return true
}

func (e *endpoint) close() {
	for _, m := range e.members {
		_ = m.client.Close()
	}
	e.members = nil
}

func (e *endpoint) status() Status {
	st := Status{GroupID: e.group.ID, Name: e.group.Name, Running: !e.disabled, Tools: e.toolCount, Members: append([]MemberState(nil), e.states...)}
	if e.disabled {
		st.ErrText = e.startErr
	}
	return st
}

// 网关对 agent 只暴露这三个元工具：先列、再看、最后调。
// 成员工具不再逐个注册到端点，避免 N 个 server × M 个工具撑爆 tools/list。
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
	server := strings.TrimSpace(req.GetString("server", ""))
	query := strings.ToLower(strings.TrimSpace(req.GetString("query", "")))

	entries := make([]toolEntry, 0, e.toolCount)
	for i := range e.members {
		m := &e.members[i]
		if server != "" && !strings.EqualFold(server, m.id) {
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
	server, err := req.RequireString("server")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 server"), nil
	}
	tool, err := req.RequireString("tool")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 tool"), nil
	}

	member, ok := e.findMember(server)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: 没有成员 %q（先用 mcp_tool_list 看可用成员）", CodeMemberUnreach, server)), nil
	}
	t, ok := findTool(member, tool)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("成员 %q 没有工具 %q（先用 mcp_tool_list 查）", server, tool)), nil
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
	server, err := req.RequireString("server")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 server"), nil
	}
	tool, err := req.RequireString("tool")
	if err != nil {
		return mcpgo.NewToolResultError("缺参数 tool"), nil
	}
	member, ok := e.findMember(server)
	if !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: 没有成员 %q", CodeMemberUnreach, server)), nil
	}
	if _, ok := findTool(member, tool); !ok {
		return mcpgo.NewToolResultError(fmt.Sprintf("成员 %q 没有工具 %q", server, tool)), nil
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
		Name: tool, Arguments: args,
	}})
	if err != nil {
		return mcpgo.NewToolResultError(fmt.Sprintf("%s: %s 调用 %s 失败: %v", CodeCallFailed, server, tool, err)), nil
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

// serveHTTP 是网关的总入口：解析 /mcp/{组}/... 并分派。
func (m *Manager) serveHTTP(w http.ResponseWriter, r *http.Request) {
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
	if e == nil || e.disabled {
		writeJSONError(w, http.StatusNotFound, CodeGroupNotFound, "该配置组端点未运行")
		return
	}
	e.serveHTTP(w, r)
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

// defaultDial 是生产连接器：stdio 起子进程；其余走 Streamable HTTP 客户端。
func defaultDial(ctx context.Context, srv model.MCPServer) (mcpClient, error) {
	switch transportOf(srv) {
	case model.TransportStdio:
		c, err := mcpclient.NewStdioMCPClient(srv.Command, envSlice(srv.Env), srv.Args...)
		if err != nil {
			return nil, fmt.Errorf("%s: 启动子进程失败(command=%s): %v", CodeMemberUnreach, srv.Command, err)
		}
		return c, nil
	default:
		url, err := normalizeURL(srv.URL)
		if err != nil {
			return nil, err
		}
		c, err := mcpclient.NewStreamableHttpClient(url)
		if err != nil {
			return nil, fmt.Errorf("%s: 创建 HTTP 客户端失败(url=%s): %v", CodeMemberUnreach, url, err)
		}
		if err := c.Start(ctx); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("%s: 连接 %s 失败: %v", CodeMemberUnreach, url, err)
		}
		return c, nil
	}
}

func transportOf(srv model.MCPServer) string {
	t := strings.TrimSpace(srv.Transport)
	if t != "" {
		return t
	}
	if strings.TrimSpace(srv.URL) != "" {
		return model.TransportHTTP
	}
	return model.TransportStdio
}

func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%s: URL 为空", CodeMemberUnreach)
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return "", fmt.Errorf("%s: URL 必须以 http:// 或 https:// 开头: %s", CodeMemberUnreach, raw)
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if !strings.Contains(raw, "://127.0.0.1") && !strings.Contains(raw, "://localhost") && !strings.Contains(raw, "://[") {
		// 不拒绝外网，但保持可读错误；这里只做长度保护。
		if len(raw) > 2048 {
			return "", fmt.Errorf("%s: URL 过长", CodeMemberUnreach)
		}
	}
	if !strings.HasSuffix(strings.TrimRight(raw, "/"), "/mcp") {
		raw = strings.TrimRight(raw, "/") + "/mcp"
	}
	return raw, nil
}

func envSlice(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	// 固定顺序，便于复现。
	sortStrings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}
