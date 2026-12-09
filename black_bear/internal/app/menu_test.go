package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"

	"github.com/egoist/mygo/ui"
)

// hasMenu 报告菜单里是否有某一项。
func hasMenu(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}

// TestMCPRowContextMenuAndEdit 覆盖 MCP 列表行的右键菜单与"编辑信息"：
// 右键打开菜单、菜单项齐全、选中后弹窗按当前条目预填。
func TestMCPRowContextMenuAndEdit(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if err := tt.RightClick("mem-go"); err != nil {
		t.Fatalf("右键 MCP 行: %v", err)
	}
	menu := tt.Menu()
	for _, want := range []string{"编辑信息…", "探测并列出工具", "复制 ID", "移除 MCP…"} {
		if !hasMenu(menu, want) {
			t.Fatalf("菜单缺少 %q；实际：%v", want, menu)
		}
	}

	if err := tt.ChooseMenuItem("编辑信息…"); err != nil {
		t.Fatalf("选「编辑信息…」: %v", err)
	}
	tt.Frame()
	if !a.editOpen {
		t.Fatal("应打开编辑弹窗")
	}
	if !tt.HasText("编辑 MCP server") {
		t.Fatalf("编辑弹窗标题缺失；实际：%v", tt.Texts())
	}
	if a.addID != "mem-go" || a.addCommand != "memmcp" {
		t.Fatalf("表单未按条目预填：id=%q command=%q", a.addID, a.addCommand)
	}
	if !tt.HasText("id（不可修改：配置组按 id 引用）") {
		t.Fatalf("编辑模式应说明 id 只读；实际：%v", tt.Texts())
	}

	// 菜单里的"启用/停用"跟随当前状态：mem-go 没写 enabled，应显示"启用"。
	a.editOpen = false
	tt.Frame()
	if err := tt.RightClick("mem-go"); err != nil {
		t.Fatalf("再次右键: %v", err)
	}
	if !hasMenu(tt.Menu(), "启用") {
		t.Fatalf("未指定 enabled 时应提供「启用」；实际：%v", tt.Menu())
	}
	tt.CloseMenu()
}

// TestSkillRowContextMenuAndEdit 覆盖 SKILL 行的右键菜单与编辑器。
func TestSkillRowContextMenuAndEdit(t *testing.T) {
	a := newTestApp(t)
	a.activePage = pageSkill
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if err := tt.RightClick("pdf-tools"); err != nil {
		t.Fatalf("右键 SKILL 行: %v", err)
	}
	menu := tt.Menu()
	for _, want := range []string{"编辑 SKILL.md…", "重新校验", "复制路径", "移除 SKILL…"} {
		if !hasMenu(menu, want) {
			t.Fatalf("菜单缺少 %q；实际：%v", want, menu)
		}
	}

	if err := tt.ChooseMenuItem("编辑 SKILL.md…"); err != nil {
		t.Fatalf("选「编辑 SKILL.md…」: %v", err)
	}
	tt.Frame()
	if !a.skillOpen || a.skillID != "pdf-tools" {
		t.Fatalf("应打开 SKILL 编辑器：open=%v id=%q", a.skillOpen, a.skillID)
	}
	if !strings.Contains(a.skillText, "处理 PDF 的规范") {
		t.Fatalf("编辑器应载入原文：%q", a.skillText)
	}
	if !tt.HasText("编辑 SKILL · pdf-tools") {
		t.Fatalf("编辑器标题缺失；实际：%v", tt.Texts())
	}
}

// TestGroupRowContextMenuAndEdit 覆盖配置组行的右键菜单与编辑表单。
func TestGroupRowContextMenuAndEdit(t *testing.T) {
	a := newTestApp(t)
	if err := a.deps.Store.UpsertGroup(model.Group{ID: "daily", Name: "日常", Members: []string{"mem-go"}}); err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}
	a.groups, _ = a.deps.Store.ListGroups()
	a.groupSel = "daily"
	a.activePage = pageGroups

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if err := tt.RightClick("日常"); err != nil {
		t.Fatalf("右键配置组行: %v", err)
	}
	menu := tt.Menu()
	for _, want := range []string{"编辑组…", "启动端点", "导出 mcp.json…", "移除配置组…"} {
		if !hasMenu(menu, want) {
			t.Fatalf("菜单缺少 %q；实际：%v", want, menu)
		}
	}

	if err := tt.ChooseMenuItem("编辑组…"); err != nil {
		t.Fatalf("选「编辑组…」: %v", err)
	}
	tt.Frame()
	if !a.groupOpen || !a.groupEdit || a.groupName != "日常" {
		t.Fatalf("编辑表单未预填：open=%v edit=%v name=%q", a.groupOpen, a.groupEdit, a.groupName)
	}
	if !tt.HasText("编辑配置组 · daily") {
		t.Fatalf("编辑组标题缺失；实际：%v", tt.Texts())
	}
}

// TestLibraryPageContentAndMenus 覆盖库页新增的"库内容"与备份行右键。
func TestLibraryPageContentAndMenus(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.deps.Store.AddMCPServerToLibrary(model.MCPServer{
		ID: "lib-mem", Transport: model.TransportStdio, Command: "memmcp",
	}); err != nil {
		t.Fatalf("AddMCPServerToLibrary: %v", err)
	}
	a.refreshLibrary()
	a.activePage = pageLibrary

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if !tt.HasText("库内容") || !tt.HasText("lib-mem") {
		t.Fatalf("库页应列出库内容；实际：%v", tt.Texts())
	}

	// 点库内容里的行会跳到 MCP 页并选中。
	if err := tt.Click("lib-mem"); err != nil {
		t.Fatalf("点库内容行: %v", err)
	}
	tt.Frame()
	if a.activePage != pageMCP || a.selectedMCP != "lib-mem" {
		t.Fatalf("应跳到 MCP 页并选中：page=%q sel=%q", a.activePage, a.selectedMCP)
	}
}

// TestMCPPageBackgroundMenu 覆盖页面空白处的右键菜单。
func TestMCPPageBackgroundMenu(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	tt.RightClickAt(500, 650)
	menu := tt.Menu()
	for _, want := range []string{"添加 MCP…", "重新扫描", "编辑扫描路径…"} {
		if !hasMenu(menu, want) {
			t.Fatalf("空白处菜单缺少 %q；实际：%v", want, menu)
		}
	}
	tt.CloseMenu()
}

// TestRemoveAsksForConfirmation 守住"移除前必须二次确认"：菜单动作只记下确认框，
// 不直接删文件。
func TestRemoveAsksForConfirmation(t *testing.T) {
	a := newTestApp(t)
	s, ok := a.findMCP("mem-go")
	if !ok {
		t.Fatal("测试数据里应有 mem-go")
	}
	a.removeMCP(s)
	if !a.confirmRemove || a.confirmOK != "移除" {
		t.Fatalf("应弹出移除确认：open=%v ok=%q", a.confirmRemove, a.confirmOK)
	}
	if !strings.Contains(a.confirmDesc, "mcp.json") {
		t.Fatalf("确认文案应说明写回源文件：%q", a.confirmDesc)
	}
	if a.confirmRemoveAction == nil {
		t.Fatal("确认后应有动作")
	}
}

// TestBackupRowContextMenu 覆盖库页备份行的右键菜单。
func TestBackupRowContextMenu(t *testing.T) {
	a := newTestApp(t)
	backup := filepath.Join(a.dataDir, "library.json.bak-20261207-100000")
	if err := os.WriteFile(backup, []byte("{}"), 0o644); err != nil {
		t.Fatalf("写备份: %v", err)
	}
	a.refreshLibrary()
	if len(a.libBackups) == 0 {
		t.Fatal("应扫到备份")
	}
	label := unixLabel(a.libBackups[0].ModifiedUnix)

	a.activePage = pageLibrary
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if err := tt.RightClick(label); err != nil {
		t.Fatalf("右键备份行: %v", err)
	}
	menu := tt.Menu()
	for _, want := range []string{"复制路径", "删除备份…"} {
		if !hasMenu(menu, want) {
			t.Fatalf("备份菜单缺少 %q；实际：%v", want, menu)
		}
	}
	tt.CloseMenu()
}

// TestAddFormTransportMapping 覆盖编辑表单对四种 transport 的保留。
func TestAddFormTransportMapping(t *testing.T) {
	a := newTestApp(t)

	cases := []struct {
		idx  int
		want string
	}{
		{0, model.TransportStdio},
		{1, model.TransportHTTP},
		{2, model.TransportSSE},
		{3, model.TransportStream},
	}
	for _, tc := range cases {
		a.addID = "x"
		a.addTransIdx = tc.idx
		a.addCommand = "x.exe"
		a.addURL = "http://127.0.0.1:1/mcp"
		srv, err := a.parseAddForm()
		if err != nil {
			t.Fatalf("idx=%d parseAddForm: %v", tc.idx, err)
		}
		if srv.Transport != tc.want {
			t.Fatalf("idx=%d transport=%q, want %q", tc.idx, srv.Transport, tc.want)
		}
	}
}
