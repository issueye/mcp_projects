package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/config"
	"blackbear/internal/mcp"
	"blackbear/internal/model"
	"blackbear/internal/probe"
	"blackbear/internal/store"

	"github.com/egoist/mygo/ui"
)

// newTestApp 组装一个完全落在临时目录里的管理台实例。
// 数据目录、库、SKILL 文件都是真的,只有探测/调用用注入的替身。
func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()

	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}

	cfg := config.Defaults()
	cfg.MCPFiles = []string{filepath.Join(dir, "mcp.json")}
	cfg.MaxScanDepth = 3

	skillDir := filepath.Join(dir, "skills", "pdf-tools")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatalf("建 skill 目录: %v", err)
	}
	skillPath := filepath.Join(skillDir, "SKILL.md")
	body := "---\nname: pdf-tools\ndescription: 处理 PDF 的规范\n---\n" + strings.Repeat("正文。", 20)
	if err := os.WriteFile(skillPath, []byte(body), 0o644); err != nil {
		t.Fatalf("写 SKILL.md: %v", err)
	}

	deps := mcp.Deps{
		Cfg:     &cfg,
		DataDir: dir,
		Store:   st,
		Scanned: []model.MCPServer{{
			ID:         "mem-go",
			Transport:  model.TransportStdio,
			Command:    "memmcp",
			Args:       []string{"-data", dir},
			Env:        map[string]string{"TOKEN": "s3cret-token"},
			SourceFile: filepath.Join(dir, "mcp.json"),
			SourceKind: model.SourceKindFile,
		}},
		Skills: []model.Skill{{
			ID:           "pdf-tools",
			Name:         "pdf-tools",
			Description:  "处理 PDF 的规范",
			Path:         skillPath,
			Root:         filepath.Join(dir, "skills"),
			Size:         int64(len(body)),
			ModifiedUnix: 1700000000,
			Issues: []model.Issue{{
				Level: model.LevelWarn, Code: "skill.body_empty", Message: "正文偏少",
			}},
		}},
	}
	return New(deps)
}

func TestHelpers(t *testing.T) {
	a := newTestApp(t)

	if got := maskEnv(map[string]string{"B": "2", "A": "1"}); got != "A=***  B=***" {
		t.Errorf("maskEnv = %q", got)
	}
	if got := enabledLabel(model.MCPServer{}); got != "未指定" {
		t.Errorf("enabledLabel(nil) = %q", got)
	}
	yes := true
	if got := enabledLabel(model.MCPServer{Enabled: &yes}); got != "启用" {
		t.Errorf("enabledLabel(true) = %q", got)
	}
	if got := endpoint(model.MCPServer{Transport: model.TransportHTTP, URL: "http://x/mcp"}); got != "http://x/mcp" {
		t.Errorf("endpoint(http) = %q", got)
	}
	if got := endpoint(model.MCPServer{Transport: model.TransportStdio, Command: "c", Args: []string{"a", "b"}}); got != "c a b" {
		t.Errorf("endpoint(stdio) = %q", got)
	}
	if got := clip("abcdef", 4); got != "abc…" {
		t.Errorf("clip = %q", got)
	}
	if got := clip("中文测试", 2); got != "中…" {
		t.Errorf("clip 中文 = %q", got)
	}

	errs, warns := issueCount([]model.Issue{
		{Level: model.LevelError}, {Level: model.LevelError}, {Level: model.LevelWarn}, {Level: model.LevelInfo},
	})
	if errs != 2 || warns != 1 {
		t.Errorf("issueCount = %d/%d", errs, warns)
	}

	if got := keepOrPick("b", []string{"a", "b"}); got != "b" {
		t.Errorf("keepOrPick 保留 = %q", got)
	}
	if got := keepOrPick("z", []string{"a", "b"}); got != "a" {
		t.Errorf("keepOrPick 重挑 = %q", got)
	}
	if got := keepOrPick("", nil); got != "" {
		t.Errorf("keepOrPick 空 = %q", got)
	}

	a.query = "MEM"
	if got := a.filterMCP(); len(got) != 1 || got[0].ID != "mem-go" {
		t.Errorf("filterMCP 命中 = %+v", got)
	}
	a.query = "zzz"
	if got := a.filterMCP(); len(got) != 0 {
		t.Errorf("filterMCP 不该命中 = %+v", got)
	}
	a.query = "pdf"
	if got := a.filterSkills(); len(got) != 1 {
		t.Errorf("filterSkills 命中 = %+v", got)
	}
}

// TestMCPPageRendersAndMasksEnv 是 UI 的冒烟:整窗按 1280x800 画一帧,
// 断言列表、详情、动作按钮都在,且 env 的**值**不出现在界面上。
func TestMCPPageRendersAndMasksEnv(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	for _, want := range []string{"black_bear", "MCP 服务", "mem-go", "连接并列出工具", "TOKEN=***"} {
		if !tt.HasText(want) {
			t.Fatalf("首屏应有 %q;实际文本:%v", want, tt.Texts())
		}
	}
	if tt.HasText("s3cret-token") {
		t.Fatal("env 的值不能出现在界面上(必须打码)")
	}

	// 搜索无命中时给"没有匹配"的空状态,而不是"还没扫描到"。
	// 详情面板仍显示当前选中项(它没被搜索过滤),所以只断言空状态文案与无数据文案的区分。
	a.query = "nope"
	tt.Frame()
	if !tt.HasText("没有匹配的 MCP") {
		t.Fatalf("搜索无命中应给匹配空状态;实际:%v", tt.Texts())
	}
	if tt.HasText("还没有扫描到 MCP") {
		t.Fatalf("有数据时不该说「还没有扫描到」;实际:%v", tt.Texts())
	}
}

// TestPagesSwitch 覆盖四个页面的切换:库页与设置页不再是占位。
func TestPagesSwitch(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if err := tt.Click("库"); err != nil {
		t.Fatalf("点导航「库」: %v", err)
	}
	tt.Frame()
	if !tt.HasText("导入 mcp.json") || !tt.HasText("备份") {
		t.Fatalf("库页内容缺失;实际:%v", tt.Texts())
	}

	if err := tt.Click("设置"); err != nil {
		t.Fatalf("点导航「设置」: %v", err)
	}
	tt.Frame()
	for _, want := range []string{"保存配置", "mcpFiles", "扫描深度"} {
		if !tt.HasText(want) {
			t.Fatalf("设置页应有 %q;实际:%v", want, tt.Texts())
		}
	}

	if err := tt.Click("SKILL"); err != nil {
		t.Fatalf("点导航「SKILL」: %v", err)
	}
	tt.Frame()
	if !tt.HasText("pdf-tools") || !tt.HasText("校验") {
		t.Fatalf("SKILL 页应显示条目与校验按钮;实际:%v", tt.Texts())
	}
}

// TestProbeAndCallResultsRender 覆盖探测结果(含 inputSchema 折叠块)与调用结果的渲染。
func TestProbeAndCallResultsRender(t *testing.T) {
	a := newTestApp(t)
	a.probeID = "mem-go"
	a.probeRes = probe.ProbeResult{
		OK:              true,
		ServerInfo:      probe.ServerInfo{Name: "fake", Version: "1.2"},
		ProtocolVersion: "2025-11-25",
		MS:              7,
		Tools: []probe.ToolInfo{{
			Name:        "search",
			Description: "搜索记忆",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{"q": map[string]any{"type": "string"}}},
		}},
	}
	a.callServer = "mem-go"
	a.callText = `{"ok":true,"hits":3}`

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	for _, want := range []string{"search", "搜索记忆", "调用结果", `{"ok":true,"hits":3}`} {
		if !tt.HasText(want) {
			t.Fatalf("应显示 %q;实际:%v", want, tt.Texts())
		}
	}

	// 调用弹窗:选工具 + JSON 参数输入。
	a.callTool = "search"
	a.callArgs = `{"q":"x"}`
	a.callOpen = true
	tt.Frame()
	for _, want := range []string{"调用工具 · mem-go", "参数(JSON 对象"} {
		if !tt.HasText(want) {
			t.Fatalf("调用弹窗应有 %q;实际:%v", want, tt.Texts())
		}
	}

	// 二次确认框:调用前的硬要求。
	a.callOpen = false
	a.confirmCall = true
	tt.Frame()
	if !tt.HasText("确认执行") {
		t.Fatalf("应有二次确认框;实际:%v", tt.Texts())
	}
	if !tt.HasText("取消") || !tt.HasText("确认调用") {
		t.Fatalf("确认框应有两个按钮;实际:%v", tt.Texts())
	}
}

// TestSettingsSaveWritesConfig 覆盖设置页的保存:按草稿写 config.json。
func TestSettingsSaveWritesConfig(t *testing.T) {
	a := newTestApp(t)
	a.ensureDraft()
	a.draftProbe = 33
	a.draftCall = 77
	a.draftDepth = 4
	a.draft.SkillRoots = append(a.draft.SkillRoots, filepath.Join(a.dataDir, "skills"))

	a.saveSettings()

	raw, err := os.ReadFile(config.Path(a.dataDir))
	if err != nil {
		t.Fatalf("读 config.json: %v", err)
	}
	for _, want := range []string{`"probeTimeoutSec": 33`, `"callTimeoutSec": 77`, `"maxScanDepth": 4`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("config.json 缺少 %q:\n%s", want, raw)
		}
	}
}

// TestSettingsDraftDoesNotAliasConfig 守住"草稿与生效配置不共享底层数组"。
// 不深拷贝时,在设置页敲一个字就会改到 a.cfg,"放弃修改"也回不去。
func TestSettingsDraftDoesNotAliasConfig(t *testing.T) {
	a := newTestApp(t)
	original := a.cfg.MCPFiles[0]

	a.ensureDraft()
	a.draft.MCPFiles[0] = `C:\changed\mcp.json`
	if a.cfg.MCPFiles[0] != original {
		t.Fatalf("编辑草稿改到了生效配置: %q", a.cfg.MCPFiles[0])
	}

	// 放弃修改:重新拷一份,草稿回到生效值。
	a.draftReady = false
	a.ensureDraft()
	if a.draft.MCPFiles[0] != original {
		t.Fatalf("放弃修改后草稿应回到 %q,实际 %q", original, a.draft.MCPFiles[0])
	}
}

// TestEmptyStates 验收 8.4 的"无数据时显示 Empty,不许白屏":
// 没有任何 MCP/SKILL 时,MCP 页与 SKILL 页都要给出空状态与下一步提示。
func TestEmptyStates(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	cfg := config.Defaults()
	cfg.MCPFiles = nil
	cfg.SkillRoots = nil
	cfg.SearchRoots = nil

	a := New(mcp.Deps{Cfg: &cfg, DataDir: dir, Store: st})
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if !tt.HasText("还没有扫描到 MCP") {
		t.Fatalf("MCP 页应给空状态;实际:%v", tt.Texts())
	}
	if !tt.HasText("库 0/0") {
		t.Fatalf("状态条应有库统计;实际:%v", tt.Texts())
	}

	if err := tt.Click("SKILL"); err != nil {
		t.Fatalf("点导航「SKILL」: %v", err)
	}
	tt.Frame()
	if !tt.HasText("还没有扫描到 SKILL") {
		t.Fatalf("SKILL 页应给空状态;实际:%v", tt.Texts())
	}
}
