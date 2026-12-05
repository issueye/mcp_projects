// Package probe 连接真实的 MCP server 并列出工具、调用工具。
//
// 两条传输:
//   - stdio:启动子进程,走 client.NewStdioMCPClient;
//   - http/sse:走 client.NewStreamableHttpClient(URL 缺省补 /mcp)。
//
// 设计要点:把「建立连接」抽成包内可替换的 connector,这样 probe 的重逻辑
// (结果装配、错误分类、超时、tools 转换)可以在单测里用进程内假 client 覆盖,
// 不必真的起子进程或监听端口。
//
// 安全约束:错误文本只允许出现 env 的**键名**,绝不打印值 —— env 里常有 token。
package probe

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	mcpclient "github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"

	"blackbear/internal/model"
)

const (
	// DefaultTimeout 是探测的缺省超时,与 config.probeTimeoutSec 的缺省值一致。
	DefaultTimeout = 20 * time.Second
	// DefaultCallTimeout 是调用工具的超时,与 config.callTimeoutSec 的缺省值一致。
	DefaultCallTimeout = 60 * time.Second

	// stderrTailLimit 是最多回传的 stderr 字节数(只取尾部,避免刷屏)。
	stderrTailLimit = 2048
	// stderrDrainWait 是 Close 之后等待 stderr goroutine 收尾的上限。
	stderrDrainWait = 200 * time.Millisecond
)

// 稳定错误码:给 MCP 工具的 toolError 用,不要改字面值。
const (
	CodeBadRequest   = "probe.bad_request"
	CodeConnect      = "probe.connect_failed"
	CodeInitialize   = "probe.initialize_failed"
	CodeListTools    = "probe.list_tools_failed"
	CodeCallTool     = "probe.call_failed"
	CodeTimeout      = "probe.timeout"
	CodeNotSupported = "probe.transport_unsupported"
)

// ServerInfo 是 MCP server 自报的名字与版本。
type ServerInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// ToolInfo 是一个被列出的工具。
//
// InputSchema 之所以是 map[string]any 而不是 json.RawMessage:json.RawMessage
// 底层是 []byte,jsonschema.For 会把它推导成 "整数数组"(items: {type:integer}),
// 于是 bb_mcp_probe 的 outputSchema 会把 tools[].inputSchema 声明成数组类型,
// 客户端按 schema 校验时拿到真实的对象 schema 反而判为不合规。
type ToolInfo struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema,omitempty"`
}

// ProbeResult 是一次探测的结果。失败时 OK=false,原因写在 ErrText(不抛 panic)。
type ProbeResult struct {
	OK              bool       `json:"ok"`
	ServerInfo      ServerInfo `json:"serverInfo"`
	ProtocolVersion string     `json:"protocolVersion,omitempty"`
	Tools           []ToolInfo `json:"tools"`
	MS              int64      `json:"ms"`
	ErrText         string     `json:"errText,omitempty"`
	StderrTail      string     `json:"stderrTail,omitempty"`
}

// ToolCount 是工具数量,方便上层直接取。
func (r ProbeResult) ToolCount() int { return len(r.Tools) }

// CallResult 是一次工具调用的结果。
type CallResult struct {
	IsError    bool   `json:"isError"`
	Text       string `json:"text"`
	Structured any    `json:"structured,omitempty"`
	MS         int64  `json:"ms"`
}

// Client 是探测与网关共用的最小客户端能力集。
//
// *mcpclient.Client 天然满足它;测试可注入任意实现(包括进程内客户端),
// 因此 probe 的核心逻辑无需真实子进程即可覆盖。Start 刻意不在接口内:
// stdio 客户端自启动,http 客户端由 Connector 负责 Start。
type Client interface {
	Initialize(ctx context.Context, request mcpgo.InitializeRequest) (*mcpgo.InitializeResult, error)
	ListTools(ctx context.Context, request mcpgo.ListToolsRequest) (*mcpgo.ListToolsResult, error)
	CallTool(ctx context.Context, request mcpgo.CallToolRequest) (*mcpgo.CallToolResult, error)
	Close() error
}

// Connector 建立到一个 MCP server 的连接,并可附带 stderr 读取器(stdio 才有)。
type Connector func(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error)

// dial 是当前使用的连接器。测试通过替换它注入进程内客户端。
// 生产代码不要改写它;替换只在单测里、且必须 defer 恢复。
var dial Connector = DefaultDial

// setDialForTest 仅供同包单测替换连接器,返回一个恢复函数。
func setDialForTest(c Connector) func() {
	prev := dial
	dial = c
	return func() { dial = prev }
}

// DefaultDial 是生产连接器:stdio 起子进程并带出 stderr,http/sse 走 Streamable HTTP。
//
// 导出给 gateway 复用:网关成员与"连接并列出工具"必须按同一套规则连接
// (URL 归一、env 拼装),否则会出现"探测能连上、网关却连不上"的分叉。
// 返回的 stderr 读取器由调用方负责排空 —— mcp-go 自己不读它,没人读的话
// 子进程写满管道就会卡死(见 Probe 的 stderrTailer 与 gateway 的 drain)。
func DefaultDial(ctx context.Context, srv model.MCPServer) (Client, io.Reader, error) {
	switch transportOf(srv) {
	case model.TransportStdio:
		// NewStdioMCPClient 会自动启动子进程(见 mcp-go 文档的 NOTICE)。
		c, err := mcpclient.NewStdioMCPClient(srv.Command, envSlice(srv.Env), srv.Args...)
		if err != nil {
			return nil, nil, fmt.Errorf("启动子进程失败(command=%s): %v", srv.Command, err)
		}
		var stderr io.Reader
		if r, ok := mcpclient.GetStderr(c); ok {
			stderr = r
		}
		return c, stderr, nil
	default:
		// http / sse / streamable-http 统一走 Streamable HTTP 客户端。
		u, err := normalizeURL(srv.URL)
		if err != nil {
			return nil, nil, err
		}
		c, err := mcpclient.NewStreamableHttpClient(u)
		if err != nil {
			return nil, nil, fmt.Errorf("创建 HTTP 客户端失败(url=%s): %v", u, err)
		}
		if err := c.Start(ctx); err != nil {
			_ = c.Close()
			return nil, nil, fmt.Errorf("连接 %s 失败: %v", u, err)
		}
		return c, nil, nil
	}
}

// normalizeURL 校验 URL 并在缺省时补 /mcp(SPEC 5.5 要求)。
func normalizeURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("URL 为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("URL 无法解析: %v", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("URL 缺少 scheme 或 host: %s", raw)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("URL scheme 只支持 http/https: %s", u.Scheme)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/mcp"
	}
	return u.String(), nil
}

// envSlice 把 Env 拼成 KEY=VALUE(按 key 排序,保证可复现)。
// 注意:值只交给子进程,永远不要写进错误文本或结果里。
func envSlice(env map[string]string) []string {
	if len(env) == 0 {
		return nil
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// envKeys 返回 env 的键名列表,用于错误提示(只列键,不含值)。
func envKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// redactMinBytes 是 env 值参与打码的最短字节数。过短的值(true、8080 这类)
// 出现在日志里通常是普通文本,打码反而会把输出搅乱;真正的 token / 密钥
// 几乎都远长于它。
const redactMinBytes = 6

// RedactSecrets 把 text 里出现的 env **值**替换成 ***。
//
// 子进程的 stderr 与它返回的错误文本不受本工具控制:server 若把配置连
// token 一起打印出来,原样回传就等于把密钥送进模型上下文与会话日志。
// 凡是带出子进程文本的地方(errText / stderrTail / 成员连接错误)都要
// 先过这一道。值按长度降序替换,避免短值先命中把长值截断。
func RedactSecrets(text string, env map[string]string) string {
	if text == "" || len(env) == 0 {
		return text
	}
	values := make([]string, 0, len(env))
	for _, v := range env {
		if len(v) >= redactMinBytes {
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		return text
	}
	sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, "***")
	}
	return text
}

// transportOf 返回生效的 transport:未写时按 command/url 推断。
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

// validateServer 校验连接所需的最小条件,错误码与提示都面向自纠。
func validateServer(srv model.MCPServer) *model.Issue {
	t := transportOf(srv)
	if !model.ValidTransport(t) {
		return &model.Issue{
			Level:   model.LevelError,
			Code:    CodeNotSupported,
			Message: fmt.Sprintf("transport %q 不受支持", srv.Transport),
			Hint:    "transport 只能是 stdio / http / streamable-http / sse",
		}
	}
	switch t {
	case model.TransportStdio:
		if strings.TrimSpace(srv.Command) == "" {
			return &model.Issue{
				Level:   model.LevelError,
				Code:    CodeBadRequest,
				Message: fmt.Sprintf("MCP %q 是 stdio 传输,但 command 为空", srv.ID),
				Hint:    "在配置里补 command(可执行文件名或绝对路径)",
			}
		}
	default:
		if strings.TrimSpace(srv.URL) == "" {
			return &model.Issue{
				Level:   model.LevelError,
				Code:    CodeBadRequest,
				Message: fmt.Sprintf("MCP %q 是 %s 传输,但 url 为空", srv.ID, t),
				Hint:    "补 url(形如 http://127.0.0.1:8766/mcp)",
			}
		}
	}
	return nil
}

// Probe 连接 srv 并列出它的工具。
//
// 无论成功失败都会 Close 客户端(stdio 场景即杀掉子进程),不留孤儿进程。
// 失败时返回 OK=false 的结果 + 非 nil 的 error,调用方据此转成 toolError。
func Probe(ctx context.Context, srv model.MCPServer, timeout time.Duration) (ProbeResult, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	start := time.Now()

	res := ProbeResult{Tools: []ToolInfo{}}
	// fail 里的文本可能混着子进程自己打印的内容,一律先按 env 值打码。
	fail := func(code, msg, hint string) (ProbeResult, error) {
		msg = RedactSecrets(msg, srv.Env)
		res.OK = false
		res.MS = time.Since(start).Milliseconds()
		res.ErrText = msg
		return res, &Error{Code: code, Message: msg, Hint: hint}
	}

	if issue := validateServer(srv); issue != nil {
		return fail(issue.Code, issue.Message, issue.Hint)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	c, stderr, err := dial(ctx, srv)
	if err != nil {
		// dial 的错误里已带 command 或 url,但不含 env 值。
		return fail(CodeConnect, err.Error(), hintForTransport(transportOf(srv)))
	}
	if c == nil {
		return fail(CodeConnect, "连接器没有返回客户端", "")
	}

	// stderr 采集要在 Close 之前开始,Close 之后再收尾取尾部。
	var tail *stderrTailer
	if stderr != nil {
		tail = startStderrTail(stderr, stderrTailLimit)
	}
	closeAndCollect := func() {
		// Close 对 stdio 会杀子进程;对 http 会关连接。失败也要继续往下走。
		_ = c.Close()
		if tail != nil {
			res.StderrTail = RedactSecrets(tail.stop(stderrDrainWait), srv.Env)
		}
	}

	initRes, err := c.Initialize(ctx, mcpgo.InitializeRequest{
		Params: mcpgo.InitializeParams{
			ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcpgo.Implementation{Name: "black-bear", Version: "0.1.0"},
		},
	})
	if err != nil {
		closeAndCollect()
		return fail(classify(ctx, err, CodeInitialize),
			"初始化失败: "+err.Error(), hintForTransport(transportOf(srv)))
	}

	res.ServerInfo = ServerInfo{Name: initRes.ServerInfo.Name, Version: initRes.ServerInfo.Version}
	res.ProtocolVersion = initRes.ProtocolVersion

	listed, err := c.ListTools(ctx, mcpgo.ListToolsRequest{})
	if err != nil {
		closeAndCollect()
		return fail(classify(ctx, err, CodeListTools),
			"列出工具失败: "+err.Error(), hintForTransport(transportOf(srv)))
	}

	res.Tools = convertTools(listed)
	closeAndCollect()

	res.OK = true
	res.MS = time.Since(start).Milliseconds()
	return res, nil
}

// Call 在 srv 上调用一个工具。args 为 nil 时按空参数调用。
//
// 与 Probe 一样:成功失败都 Close,超时即杀子进程。
func Call(ctx context.Context, srv model.MCPServer, tool string, args map[string]any, timeout time.Duration) (CallResult, error) {
	if timeout <= 0 {
		timeout = DefaultCallTimeout
	}
	start := time.Now()

	res := CallResult{}
	fail := func(code, msg, hint string) (CallResult, error) {
		msg = RedactSecrets(msg, srv.Env)
		res.MS = time.Since(start).Milliseconds()
		return res, &Error{Code: code, Message: msg, Hint: hint}
	}

	if strings.TrimSpace(tool) == "" {
		return fail(CodeBadRequest, "tool 名不能为空", "先 bb_mcp_probe 列出该 MCP 有哪些工具")
	}
	if issue := validateServer(srv); issue != nil {
		return fail(issue.Code, issue.Message, issue.Hint)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	c, stderr, err := dial(ctx, srv)
	if err != nil {
		return fail(CodeConnect, err.Error(), hintForTransport(transportOf(srv)))
	}
	if c == nil {
		return fail(CodeConnect, "连接器没有返回客户端", "")
	}
	if stderr != nil {
		startStderrTail(stderr, stderrTailLimit) // 调用场景不回收 stderr,仅防止管道阻塞
	}
	defer func() { _ = c.Close() }()

	if _, err := c.Initialize(ctx, mcpgo.InitializeRequest{
		Params: mcpgo.InitializeParams{
			ProtocolVersion: mcpgo.LATEST_PROTOCOL_VERSION,
			ClientInfo:      mcpgo.Implementation{Name: "black-bear", Version: "0.1.0"},
		},
	}); err != nil {
		return fail(classify(ctx, err, CodeInitialize), "初始化失败: "+err.Error(),
			hintForTransport(transportOf(srv)))
	}

	callRes, err := c.CallTool(ctx, mcpgo.CallToolRequest{
		Params: mcpgo.CallToolParams{Name: tool, Arguments: args},
	})
	if err != nil {
		return fail(classify(ctx, err, CodeCallTool), "调用工具失败: "+err.Error(),
			"用 bb_mcp_probe 确认工具名与参数 schema")
	}

	res.IsError = callRes.IsError
	res.Text = extractText(callRes)
	res.Structured = callRes.StructuredContent
	res.MS = time.Since(start).Milliseconds()
	return res, nil
}

// convertTools 把 mcp-go 的 Tool 转成 ToolInfo,保留原始 input schema。
func convertTools(listed *mcpgo.ListToolsResult) []ToolInfo {
	out := make([]ToolInfo, 0, len(listed.Tools))
	for _, t := range listed.Tools {
		info := ToolInfo{Name: t.Name, Description: t.Description}
		// RawInputSchema 优先(手写 schema 的工具只填它);否则把生成的
		// ToolArgumentsSchema 序列化后转成 map。拿不到就留空 map(不留 nil)。
		var raw []byte
		if len(t.RawInputSchema) > 0 {
			raw = []byte(t.RawInputSchema)
		} else if b, err := json.Marshal(t.InputSchema); err == nil {
			raw = b
		}

		schema := map[string]any{}
		if len(raw) > 0 && string(raw) != "null" {
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err == nil && m != nil {
				schema = m
			}
		}
		info.InputSchema = schema
		out = append(out, info)
	}
	return out
}

// extractText 把 CallToolResult 里的文本内容拼成一段文本。
func extractText(r *mcpgo.CallToolResult) string {
	if r == nil {
		return ""
	}
	var sb strings.Builder
	for _, c := range r.Content {
		if tc, ok := mcpgo.AsTextContent(c); ok && tc != nil {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// classify 把 ctx 超时单独拎出来,避免上层把它当普通失败。
func classify(ctx context.Context, err error, fallback string) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return CodeTimeout
	}
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return CodeTimeout
	}
	return fallback
}

// hintForTransport 给出面向人的自纠提示。
func hintForTransport(transport string) string {
	switch transport {
	case model.TransportStdio:
		return "确认 command 存在且可执行;env 只需键名时先检查键是否拼错(值不会显示)"
	default:
		return "确认该 URL 上确实跑着 MCP server(默认路径 /mcp),且本机网络可达"
	}
}

// Error 是带稳定错误码与提示的探测错误,便于上层直接映射成 toolError。
type Error struct {
	Code    string
	Message string
	Hint    string
}

func (e *Error) Error() string { return e.Message }

// Code 返回稳定错误码;不是 *Error 时给空串,调用方用自己的兜底码。
func CodeOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// HintOf 返回提示文本;不是 *Error 时为空。
func HintOf(err error) string {
	var pe *Error
	if errors.As(err, &pe) {
		return pe.Hint
	}
	return ""
}

// stderrTailer 在后台消费子进程 stderr,只保留尾部若干字节。
//
// 目的有二:① 子进程 stderr 写满管道会阻塞它,必须持续读走;
// ② 探测失败时把最后几行带回来,便于定位(不是主信息通道)。
type stderrTailer struct {
	mu       sync.Mutex
	buf      []byte
	limit    int
	done     chan struct{}
	stopOnce sync.Once
}

func startStderrTail(r io.Reader, limit int) *stderrTailer {
	t := &stderrTailer{limit: limit, done: make(chan struct{})}
	go func() {
		defer close(t.done)
		br := bufio.NewReader(r)
		for {
			chunk, err := br.ReadBytes('\n')
			if len(chunk) > 0 {
				t.append(chunk)
			}
			if err != nil {
				return
			}
		}
	}()
	return t
}

// append 追加一段内容,超出上限时裁掉最前面的部分。
func (t *stderrTailer) append(b []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, b...)
	if t.limit > 0 && len(t.buf) > t.limit {
		t.buf = t.buf[len(t.buf)-t.limit:]
	}
}

// stop 等 goroutine 收尾(最多 wait)并返回当前尾部文本。
func (t *stderrTailer) stop(wait time.Duration) string {
	t.stopOnce.Do(func() {
		select {
		case <-t.done:
		case <-time.After(wait):
		}
	})
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
