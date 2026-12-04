package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/client"
	mcpgo "github.com/mark3labs/mcp-go/mcp"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/probe"
	"blackbear/internal/store"
)

// wantTools 是 SPEC 5.6 钉死的 11 个工具名,顺序与表一致。
// 名字不许改 —— 这是对 agent 的公开契约。
var wantTools = []string{
	"bb_status",
	"bb_scan",
	"bb_mcp_list",
	"bb_mcp_probe",
	"bb_mcp_call",
	"bb_skill_list",
	"bb_skill_search",
	"bb_skill_read",
	"bb_validate",
	"bb_import",
	"bb_export",
}

// newTestDeps 组装一套完全落盘的测试依赖(库在 t.TempDir,不碰用户数据目录)。
func newTestDeps(t *testing.T) Deps {
	t.Helper()
	dir := t.TempDir()

	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	cfg := config.Defaults()
	cfg.MCPFiles = []string{filepath.Join(dir, "mcp.json")}
	cfg.ProbeTimeoutSec = 5
	cfg.CallTimeoutSec = 5
	cfg.MaxScanDepth = 6

	// 一个文件来源的 MCP + 一个 skill,供只读工具断言用。
	scanned := []model.MCPServer{{
		ID:         "mem-go",
		Transport:  model.TransportStdio,
		Command:    "memmcp",
		Args:       []string{"-data", dir},
		Env:        map[string]string{"TOKEN": "should-not-leak"},
		SourceFile: filepath.Join(dir, "mcp.json"),
		SourceKind: model.SourceKindFile,
	}}

	skillRoot := filepath.Join(dir, "skills")
	skillDir := filepath.Join(skillRoot, "pdf-tools")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("建 skill 目录: %v", err)
	}
	skillBody := "---\nname: pdf-tools\ndescription: 处理 PDF 的规范\n---\n" +
		strings.Repeat("正文内容。", 20) + "\n"
	skillPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillPath, []byte(skillBody), 0o644); err != nil {
		t.Fatalf("写 SKILL.md: %v", err)
	}

	skills := []model.Skill{{
		ID:          "pdf-tools",
		Name:        "pdf-tools",
		Description: "处理 PDF 的规范",
		Path:        skillPath,
		Root:        skillRoot,
		Body:        strings.Repeat("正文内容。", 20) + "\n",
	}}

	return Deps{Cfg: &cfg, DataDir: dir, Store: st, Scanned: scanned, Skills: skills}
}

// newTestSession 建立一条进程内 MCP 会话(与 adago/browser-use 的做法一致)。
func newTestSession(t *testing.T, d Deps) *client.Client {
	t.Helper()
	ctx := context.Background()
	srv := NewServer(d)
	c, err := client.NewInProcessClient(srv)
	if err != nil {
		t.Fatalf("NewInProcessClient: %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	initReq := mcpgo.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcpgo.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcpgo.Implementation{Name: "test-client", Version: "0"}
	if _, err := c.Initialize(ctx, initReq); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// callTool 走真实 MCP 会话调用工具。
func callTool(t *testing.T, sess *client.Client, name string, args map[string]any) *mcpgo.CallToolResult {
	t.Helper()
	res, err := sess.CallTool(context.Background(), mcpgo.CallToolRequest{
		Params: mcpgo.CallToolParams{Name: name, Arguments: args},
	})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return res
}

// contentText 把结果里的文本内容拼起来。
func contentText(t *testing.T, res *mcpgo.CallToolResult) string {
	t.Helper()
	var sb bytes.Buffer
	for _, c := range res.Content {
		if tc, ok := mcpgo.AsTextContent(c); ok && tc != nil {
			sb.WriteString(tc.Text)
		}
	}
	return sb.String()
}

// TestEveryToolHasGeneratedSchema 验收③:走 NewInProcessClient → ListTools,
// 断言恰好 11 个工具、名字与 SPEC 表逐条一致、description 非空、
// inputSchema 为 object、outputSchema 非 nil。
func TestEveryToolHasGeneratedSchema(t *testing.T) {
	sess := newTestSession(t, newTestDeps(t))

	tools, err := sess.ListTools(context.Background(), mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tools.Tools) != 11 {
		t.Fatalf("工具数 = %d, 期望恰好 11", len(tools.Tools))
	}

	// 名字集合必须与 SPEC 表完全相同(不多不少不改名)。
	got := map[string]bool{}
	for _, tool := range tools.Tools {
		got[tool.Name] = true
	}
	for _, want := range wantTools {
		if !got[want] {
			t.Errorf("缺少工具 %s", want)
		}
	}
	if len(got) != len(wantTools) {
		t.Errorf("工具名有多余项: %v", got)
	}

	for _, tool := range tools.Tools {
		raw, err := json.Marshal(tool)
		if err != nil {
			t.Fatalf("marshal %s: %v", tool.Name, err)
		}
		if strings.TrimSpace(tool.Description) == "" {
			t.Errorf("%s 缺少 description", tool.Name)
		}
		if !bytes.Contains(raw, []byte(`"inputSchema"`)) || !bytes.Contains(raw, []byte(`"type":"object"`)) {
			t.Errorf("%s 输入 schema 不是 object: %s", tool.Name, raw)
		}
		if !bytes.Contains(raw, []byte(`"outputSchema"`)) {
			t.Errorf("%s 缺少 outputSchema: %s", tool.Name, raw)
		}
	}
}

// TestToolsListedMatchesSpec 复核工具名逐个落在 SPEC 表里(顺序无关)。
func TestToolsListedMatchesSpec(t *testing.T) {
	sess := newTestSession(t, newTestDeps(t))
	tools, err := sess.ListTools(context.Background(), mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatal(err)
	}

	names := make([]string, 0, len(tools.Tools))
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	for _, n := range names {
		if !containsStr(wantTools, n) {
			t.Fatalf("出现了 SPEC 之外的工具名: %s", n)
		}
	}
	if len(names) != len(wantTools) {
		t.Fatalf("工具数 %d 与 SPEC 的 %d 不一致", len(names), len(wantTools))
	}
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// TestBBMcpCallRequiresConfirm 验收④前半:未传 confirm 时必须 isError 且含 confirm_required,
// **且不得真的发起调用**(否则等于绕过二次确认)。
func TestBBMcpCallRequiresConfirm(t *testing.T) {
	d := newTestDeps(t)

	called := false
	d.CallFn = func(ctx context.Context, srv model.MCPServer, tool string, args map[string]any, timeout time.Duration) (probe.CallResult, error) {
		called = true
		return probe.CallResult{Text: "不应被调用"}, nil
	}
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_call", map[string]any{
		"id":   "mem-go",
		"tool": "search",
		"args": map[string]any{"q": "x"},
	})
	if !res.IsError {
		t.Fatal("未传 confirm 应返回 isError")
	}
	if !strings.Contains(contentText(t, res), "confirm_required") {
		t.Fatalf("错误文本应含 confirm_required,实际: %s", contentText(t, res))
	}
	if called {
		t.Fatal("未确认时绝不能真的调用 MCP 工具")
	}

	// 显式传 false 同样拒绝。
	res = callTool(t, sess, "bb_mcp_call", map[string]any{
		"id":      "mem-go",
		"tool":    "search",
		"confirm": false,
	})
	if !res.IsError || !strings.Contains(contentText(t, res), "confirm_required") {
		t.Fatalf("confirm=false 也应被拒: %s", contentText(t, res))
	}
	if called {
		t.Fatal("confirm=false 时也绝不能真的调用")
	}
}

// TestBBMcpCallWithConfirmCallsProbe 验收④后半:传 confirm:true 才真正走 probe.Call。
func TestBBMcpCallWithConfirmCallsProbe(t *testing.T) {
	d := newTestDeps(t)

	var gotTool string
	var gotArgs map[string]any
	d.CallFn = func(ctx context.Context, srv model.MCPServer, tool string, args map[string]any, timeout time.Duration) (probe.CallResult, error) {
		gotTool = tool
		gotArgs = args
		return probe.CallResult{Text: "调用结果 OK", MS: 12}, nil
	}
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_call", map[string]any{
		"id":      "mem-go",
		"tool":    "search",
		"args":    map[string]any{"q": "memory"},
		"confirm": true,
	})
	if res.IsError {
		t.Fatalf("已确认的调用不该失败: %s", contentText(t, res))
	}
	if gotTool != "search" {
		t.Fatalf("应把工具名透传到 probe.Call,实际 %q", gotTool)
	}
	if gotArgs["q"] != "memory" {
		t.Fatalf("应把参数透传,实际 %v", gotArgs)
	}
	if !strings.Contains(contentText(t, res), "调用结果 OK") {
		t.Fatalf("应返回调用结果文本: %s", contentText(t, res))
	}
}

// TestBBImportRequiresConfirm 覆盖 bb_import 也要求 confirm:true。
func TestBBImportRequiresConfirm(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_import", map[string]any{"path": filepath.Join(d.DataDir, "mcp.json")})
	if !res.IsError || !strings.Contains(contentText(t, res), "confirm_required") {
		t.Fatalf("bb_import 未确认应报 confirm_required: %s", contentText(t, res))
	}

	// 库不该被写过。
	if _, err := os.Stat(d.Store.Path()); err == nil {
		// library.json 被创建说明写库发生了:允许空库,但条目必须为 0。
		lib, lerr := d.Store.Load()
		if lerr != nil {
			t.Fatalf("Load: %v", lerr)
		}
		if len(lib.MCPServers) != 0 {
			t.Fatalf("未确认的导入不该写进条目,实际 %d", len(lib.MCPServers))
		}
	}
}

// TestBBExportRequiresConfirm 覆盖 bb_export 也要求 confirm:true,且不写盘。
func TestBBExportRequiresConfirm(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	dest := filepath.Join(t.TempDir(), "out.json")
	res := callTool(t, sess, "bb_export", map[string]any{"kind": "mcp", "dest": dest})
	if !res.IsError || !strings.Contains(contentText(t, res), "confirm_required") {
		t.Fatalf("bb_export 未确认应报 confirm_required: %s", contentText(t, res))
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("未确认的导出不该写盘")
	}
}

// TestBBStatus 覆盖 bb_status:返回数据目录、配置摘要与库统计。
func TestBBStatus(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_status", nil)
	if res.IsError {
		t.Fatalf("bb_status 失败: %s", contentText(t, res))
	}

	raw, _ := json.Marshal(res.StructuredContent)
	var out statusOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content 解析失败: %v (%s)", err, raw)
	}
	if out.Version != ServerVersion {
		t.Fatalf("Version = %q, 期望 %q", out.Version, ServerVersion)
	}
	if out.DataDir != d.DataDir {
		t.Fatalf("DataDir = %q, 期望 %q", out.DataDir, d.DataDir)
	}
	if out.Config.ProbeTimeoutSec != d.Cfg.ProbeTimeoutSec {
		t.Fatalf("ProbeTimeoutSec 摘要不对: %d", out.Config.ProbeTimeoutSec)
	}
	if out.ScannedMCP != 1 || out.ScannedSkills != 1 {
		t.Fatalf("扫描计数不对: %d / %d", out.ScannedMCP, out.ScannedSkills)
	}
	// mcp.json 在临时目录里不存在,应被标为"未找到"。
	if len(out.MissingMCPFiles) != 1 {
		t.Fatalf("应标记 1 个未找到的 mcp 文件,实际 %v", out.MissingMCPFiles)
	}
}

// TestBBMcpListAndSkillList 覆盖两个只读列表工具与 id 前缀过滤。
func TestBBMcpListAndSkillList(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_list", nil)
	if res.IsError {
		t.Fatalf("bb_mcp_list 失败: %s", contentText(t, res))
	}
	text := contentText(t, res)
	if !strings.Contains(text, "mem-go") {
		t.Fatalf("应列出 mem-go: %s", text)
	}
	// env 值绝不能出现在输出里。
	if strings.Contains(text, "should-not-leak") {
		t.Fatalf("列表泄漏了 env 值: %s", text)
	}

	// 前缀过滤命中 / 不命中。
	res = callTool(t, sess, "bb_mcp_list", map[string]any{"idPrefix": "mem"})
	if res.IsError || !strings.Contains(contentText(t, res), "mem-go") {
		t.Fatalf("前缀 mem 应命中: %s", contentText(t, res))
	}
	res = callTool(t, sess, "bb_mcp_list", map[string]any{"idPrefix": "nope"})
	if res.IsError {
		t.Fatalf("空结果不该是错误: %s", contentText(t, res))
	}
	if strings.Contains(contentText(t, res), "mem-go") {
		t.Fatalf("前缀 nope 不该命中 mem-go: %s", contentText(t, res))
	}

	res = callTool(t, sess, "bb_skill_list", nil)
	if res.IsError {
		t.Fatalf("bb_skill_list 失败: %s", contentText(t, res))
	}
	if !strings.Contains(contentText(t, res), "pdf-tools") {
		t.Fatalf("应列出 pdf-tools: %s", contentText(t, res))
	}
}

// TestBBServersReturnNoEnvValues 是"env 值不出现在工具结果里"的回归护栏。
//
// 只断言 text 不够:structuredContent 会被模型原样读走,而它由 Out 结构体
// 序列化而来。曾经 bb_mcp_list 的 Out 直接是 []model.MCPServer,于是 env 的
// **值**跟着进了 structuredContent,与 UI 打码、probe 错误脱敏三处策略互相矛盾。
func TestBBServersReturnNoEnvValues(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	mcpPath := filepath.Join(d.DataDir, "mcp.json")
	content := `{"version":1,"servers":[{"id":"leaky","transport":"stdio","command":"c",` +
		`"env":{"TOKEN":"should-not-leak","OTHER":"x"}}]}`
	if err := os.WriteFile(mcpPath, []byte(content), 0o644); err != nil {
		t.Fatalf("写 mcp.json: %v", err)
	}

	cases := []struct {
		name string
		args map[string]any
	}{
		{"bb_mcp_list", nil},
		{"bb_scan", map[string]any{"path": mcpPath}},
	}
	for _, tc := range cases {
		res := callTool(t, sess, tc.name, tc.args)
		if res.IsError {
			t.Fatalf("%s 失败: %s", tc.name, contentText(t, res))
		}
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("%s structuredContent 序列化失败: %v", tc.name, err)
		}
		if strings.Contains(string(raw), "should-not-leak") {
			t.Fatalf("%s 的 structuredContent 泄漏了 env 值: %s", tc.name, raw)
		}
		if !strings.Contains(string(raw), "TOKEN") {
			t.Errorf("%s 应保留 env 键名以便判断缺少哪些配置: %s", tc.name, raw)
		}
	}
}

// TestBBSkillReadPagination 覆盖 bb_skill_read 的 offset/limit 行切片。
func TestBBSkillReadPagination(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_skill_read", map[string]any{"id": "pdf-tools"})
	if res.IsError {
		t.Fatalf("bb_skill_read 失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var full skillReadOut
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, raw)
	}
	if full.TotalLines == 0 || len(full.Lines) == 0 {
		t.Fatalf("应读到正文: %+v", full)
	}

	// 只读 1 行。
	res = callTool(t, sess, "bb_skill_read", map[string]any{"id": "pdf-tools", "offset": 0, "limit": 1})
	if res.IsError {
		t.Fatalf("分页读失败: %s", contentText(t, res))
	}
	raw, _ = json.Marshal(res.StructuredContent)
	var page skillReadOut
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, raw)
	}
	if len(page.Lines) != 1 {
		t.Fatalf("limit=1 应只返回 1 行,实际 %d", len(page.Lines))
	}
	if page.Lines[0] != full.Lines[0] {
		t.Fatalf("分页首行应与全文首行一致: %q vs %q", page.Lines[0], full.Lines[0])
	}

	// offset 超出范围时给空,不报错也不 panic。
	res = callTool(t, sess, "bb_skill_read", map[string]any{"id": "pdf-tools", "offset": 9999})
	if res.IsError {
		t.Fatalf("超范围 offset 不该报错: %s", contentText(t, res))
	}

	// 不存在的 id -> not_found。
	res = callTool(t, sess, "bb_skill_read", map[string]any{"id": "nope"})
	if !res.IsError || !strings.Contains(contentText(t, res), "not_found") {
		t.Fatalf("不存在的 id 应报 not_found: %s", contentText(t, res))
	}
}

// TestBBSkillSearch 覆盖 bb_skill_search 搜 name / description / 正文。
func TestBBSkillSearch(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	// 命中 name。
	res := callTool(t, sess, "bb_skill_search", map[string]any{"query": "pdf"})
	if res.IsError {
		t.Fatalf("搜索失败: %s", contentText(t, res))
	}
	if !strings.Contains(contentText(t, res), "pdf-tools") {
		t.Fatalf("搜 pdf 应命中 pdf-tools: %s", contentText(t, res))
	}

	// 命中 description。
	res = callTool(t, sess, "bb_skill_search", map[string]any{"query": "规范"})
	if res.IsError || !strings.Contains(contentText(t, res), "pdf-tools") {
		t.Fatalf("搜 description 关键词应命中: %s", contentText(t, res))
	}

	// 命中正文。
	res = callTool(t, sess, "bb_skill_search", map[string]any{"query": "正文内容"})
	if res.IsError || !strings.Contains(contentText(t, res), "命中正文") {
		t.Fatalf("搜正文应命中并标注: %s", contentText(t, res))
	}

	// 无命中不是错误。
	res = callTool(t, sess, "bb_skill_search", map[string]any{"query": "zzzz"})
	if res.IsError {
		t.Fatalf("无命中不该是错误: %s", contentText(t, res))
	}

	// 空 query -> bad_request。
	res = callTool(t, sess, "bb_skill_search", map[string]any{"query": "  "})
	if !res.IsError || !strings.Contains(contentText(t, res), "bad_request") {
		t.Fatalf("空 query 应报 bad_request: %s", contentText(t, res))
	}
}

// TestBBValidate 覆盖 bb_validate 输出 issue 与稳定码。
func TestBBValidate(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_validate", nil)
	if res.IsError {
		t.Fatalf("bb_validate 失败: %s", contentText(t, res))
	}

	raw, _ := json.Marshal(res.StructuredContent)
	var out validateOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, raw)
	}
	if out.Count != 1 {
		t.Fatalf("应校验 1 个 skill,实际 %d", out.Count)
	}

	// 造一个缺 name 的 skill,断言稳定码出现。
	badDir := filepath.Join(d.DataDir, "skills", "no-name")
	if err := os.MkdirAll(badDir, 0o755); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	badPath := filepath.Join(badDir, "SKILL.md")
	bad := "---\ndescription: 缺 name\n---\n" + strings.Repeat("正文。", 10) + "\n"
	if err := os.WriteFile(badPath, []byte(bad), 0o644); err != nil {
		t.Fatalf("写文件: %v", err)
	}
	d.Skills = append(d.Skills, model.Skill{ID: "no-name", Path: badPath, Root: filepath.Join(d.DataDir, "skills")})
	sess = newTestSession(t, d)

	res = callTool(t, sess, "bb_validate", nil)
	if res.IsError {
		t.Fatalf("bb_validate 失败: %s", contentText(t, res))
	}
	text := contentText(t, res)
	if !strings.Contains(text, "skill.name_missing") {
		t.Fatalf("应报 skill.name_missing: %s", text)
	}
	raw, _ = json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if out.ErrorItems == 0 {
		t.Fatalf("应有含 error 的条目,实际 %+v", out)
	}
}

// TestBBScanMCPFile 覆盖 bb_scan 扫 mcp.json(只读,不写库)。
func TestBBScanMCPFile(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	mcpPath := filepath.Join(d.DataDir, "mcp.json")
	content := `{"version":1,"servers":[
		{"id":"a","transport":"stdio","command":"cmd"},
		{"transport":"stdio","command":"bad"},
		{"id":"c","transport":"websocket","url":"http://x"}
	]}`
	if err := os.WriteFile(mcpPath, []byte(content), 0o644); err != nil {
		t.Fatalf("写 mcp.json: %v", err)
	}

	res := callTool(t, sess, "bb_scan", map[string]any{"path": mcpPath})
	if res.IsError {
		t.Fatalf("bb_scan 失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out scanOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, raw)
	}
	if out.Kind != "mcp" {
		t.Fatalf("kind 应为 mcp,实际 %q", out.Kind)
	}
	if out.MCPCount != 1 {
		t.Fatalf("只有 1 条合法条目,实际 %d", out.MCPCount)
	}
	if len(out.Issues) < 2 {
		t.Fatalf("应报缺 id 与非法 transport 两类 issue,实际 %+v", out.Issues)
	}
	// 只读:库不该被写进条目。
	lib, err := d.Store.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(lib.MCPServers) != 0 {
		t.Fatalf("bb_scan 不该写库,实际 %d 条", len(lib.MCPServers))
	}
}

// TestBBScanSkillDir 覆盖 bb_scan 扫 skill 目录。
func TestBBScanSkillDir(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	root := filepath.Join(d.DataDir, "skills")
	res := callTool(t, sess, "bb_scan", map[string]any{"path": root})
	if res.IsError {
		t.Fatalf("bb_scan 目录失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out scanOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if out.Kind != "skill" {
		t.Fatalf("kind 应为 skill,实际 %q", out.Kind)
	}
	if out.SkillCount == 0 {
		t.Fatalf("应扫到 skill,实际 %+v", out)
	}
}

// TestBBScanBadPath 覆盖 bb_scan 的错误路径。
func TestBBScanBadPath(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_scan", map[string]any{"path": ""})
	if !res.IsError || !strings.Contains(contentText(t, res), "bad_request") {
		t.Fatalf("空 path 应报 bad_request: %s", contentText(t, res))
	}

	res = callTool(t, sess, "bb_scan", map[string]any{"path": filepath.Join(d.DataDir, "nope.json")})
	if !res.IsError || !strings.Contains(contentText(t, res), "scan_failed") {
		t.Fatalf("不存在的文件应报 scan_failed: %s", contentText(t, res))
	}
}

// TestBBMcpProbeUsesInjectedProbe 覆盖 bb_mcp_probe 走注入的 ProbeFn,
// 并断言工具转换与 serverInfo 装配。
func TestBBMcpProbeUsesInjectedProbe(t *testing.T) {
	d := newTestDeps(t)
	d.ProbeFn = func(ctx context.Context, srv model.MCPServer, timeout time.Duration) (probe.ProbeResult, error) {
		return probe.ProbeResult{
			OK:              true,
			ServerInfo:      probe.ServerInfo{Name: "fake", Version: "1.0"},
			ProtocolVersion: "2025-11-25",
			Tools: []probe.ToolInfo{
				{Name: "search", Description: "搜索", InputSchema: map[string]any{"type": "object"}},
			},
			MS: 5,
		}, nil
	}
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_probe", map[string]any{"id": "mem-go"})
	if res.IsError {
		t.Fatalf("probe 应成功: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out mcpProbeOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析失败: %v (%s)", err, raw)
	}
	if !out.OK || out.Count != 1 {
		t.Fatalf("结果不对: %+v", out)
	}
	if out.ServerInfo.Name != "fake" {
		t.Fatalf("serverInfo 未透传: %+v", out.ServerInfo)
	}
	if !strings.Contains(contentText(t, res), "search") {
		t.Fatalf("应列出工具名: %s", contentText(t, res))
	}
}

// TestBBMcpProbeFailureIsToolError 覆盖探测失败转成 toolError(不是协议错误)。
func TestBBMcpProbeFailureIsToolError(t *testing.T) {
	d := newTestDeps(t)
	d.ProbeFn = func(ctx context.Context, srv model.MCPServer, timeout time.Duration) (probe.ProbeResult, error) {
		return probe.ProbeResult{ErrText: "连接失败: 无此命令"},
			&probe.Error{Code: "probe.connect_failed", Message: "连接失败: 无此命令", Hint: "检查 command"}
	}
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_probe", map[string]any{"id": "mem-go"})
	if !res.IsError {
		t.Fatal("探测失败应返回 isError(而非协议错误)")
	}
	text := contentText(t, res)
	if !strings.Contains(text, "probe.connect_failed") {
		t.Fatalf("应带稳定错误码 probe.connect_failed: %s", text)
	}
	if !strings.Contains(text, "无此命令") {
		t.Fatalf("应带错误文本: %s", text)
	}
}

// TestBBMcpProbeNotFound 覆盖 id 不存在。
func TestBBMcpProbeNotFound(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_mcp_probe", map[string]any{"id": "nope"})
	if !res.IsError || !strings.Contains(contentText(t, res), "not_found") {
		t.Fatalf("不存在的 id 应报 not_found: %s", contentText(t, res))
	}
}

// TestBBImportExportRoundTrip 覆盖 bb_import / bb_export 带 confirm 的真实读写。
func TestBBImportExportRoundTrip(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	// 准备一个可导入的 mcp.json。
	srcDir := t.TempDir()
	srcMCP := filepath.Join(srcDir, "in.json")
	if err := os.WriteFile(srcMCP, []byte(`{"version":1,"servers":[{"id":"x","transport":"stdio","command":"c"}]}`), 0o644); err != nil {
		t.Fatalf("写 mcp.json: %v", err)
	}

	res := callTool(t, sess, "bb_import", map[string]any{"path": srcMCP, "confirm": true})
	if res.IsError {
		t.Fatalf("导入失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var imp importOut
	if err := json.Unmarshal(raw, &imp); err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if imp.Added != 1 {
		t.Fatalf("应新增 1 条,实际 %+v", imp)
	}

	// 导出到新路径。
	outPath := filepath.Join(t.TempDir(), "out.json")
	res = callTool(t, sess, "bb_export", map[string]any{"kind": "mcp", "dest": outPath, "confirm": true})
	if res.IsError {
		t.Fatalf("导出失败: %s", contentText(t, res))
	}
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("导出文件应存在: %v", err)
	}
	exported, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("读导出文件: %v", err)
	}
	if !strings.Contains(string(exported), `"id": "x"`) {
		t.Fatalf("导出内容应含 id x: %s", exported)
	}

	// 导出 skill 需要 id。
	res = callTool(t, sess, "bb_export", map[string]any{"kind": "skill", "dest": t.TempDir(), "confirm": true})
	if !res.IsError || !strings.Contains(contentText(t, res), "bad_request") {
		t.Fatalf("kind=skill 缺 id 应报 bad_request: %s", contentText(t, res))
	}

	// 未知 kind。
	res = callTool(t, sess, "bb_export", map[string]any{"kind": "zip", "dest": outPath, "confirm": true})
	if !res.IsError || !strings.Contains(contentText(t, res), "bad_request") {
		t.Fatalf("未知 kind 应报 bad_request: %s", contentText(t, res))
	}
}

// TestServerInstructionsAndVersion 覆盖 Instructions 存在且工具名固定。
func TestServerInstructionsAndVersion(t *testing.T) {
	if ServerVersion != "0.1.0" {
		t.Fatalf("ServerVersion = %q, 期望 0.1.0", ServerVersion)
	}
	if !strings.Contains(instructions, "bb_status") {
		t.Fatal("Instructions 应提到 bb_status 起手")
	}
	if !strings.Contains(instructions, "confirm") {
		t.Fatal("Instructions 应写明 confirm 要求")
	}
	if !strings.Contains(instructions, "副作用") {
		t.Fatal("Instructions 应警示 bb_mcp_call 会真实执行副作用")
	}
}
