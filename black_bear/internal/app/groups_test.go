package app

import (
	"testing"

	"blackbear/internal/model"

	"github.com/egoist/mygo/ui"
)

func TestGroupsPageRenders(t *testing.T) {
	a := newTestApp(t)
	if err := a.deps.Store.UpsertGroup(model.Group{ID: "daily", Name: "日常", Members: []string{"mem-go"}}); err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}
	a.groups, _ = a.deps.Store.ListGroups()
	a.groupSel = "daily"
	a.activePage = pageGroups

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	for _, want := range []string{"配置组", "日常", "/mcp/daily", "启动端点", "SSE", "Streamable HTTP"} {
		if !tt.HasText(want) {
			t.Fatalf("配置组页应有 %q；实际：%v", want, tt.Texts())
		}
	}
	if tt.HasText("还没有配置组") {
		t.Fatal("有组时不该显示空状态")
	}
}

func TestGroupsEmptyState(t *testing.T) {
	a := newTestApp(t)
	a.activePage = pageGroups
	a.groups = nil
	a.groupSel = ""

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("还没有配置组") || !tt.HasText("新建组") {
		t.Fatalf("空状态缺失；实际：%v", tt.Texts())
	}
	if tt.HasText("启动端点") {
		t.Fatal("没有选中组时不该画详情")
	}
}

func TestAddFormRenders(t *testing.T) {
	a := newTestApp(t)
	a.openAddForm()
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	for _, want := range []string{"添加 MCP server", "保存到", "id（唯一，kebab-case）", "命令", "环境变量", "创建后启用", "保存后探测一次"} {
		if !tt.HasText(want) {
			t.Fatalf("表单应有 %q；实际：%v", want, tt.Texts())
		}
	}
}

func TestParseAddForm(t *testing.T) {
	a := newTestApp(t)
	a.addID = "night-mem"
	a.addTransIdx = 0
	a.addCommand = "memmcp"
	a.addArgs = "-data\nD:\\mem\n\n-verbose"
	a.addEnv = "TOKEN=x\nMEM_DB=D:\\mem\\mem_go.db\n\n"
	a.addEnabled = true

	srv, err := a.parseAddForm()
	if err != nil {
		t.Fatalf("parseAddForm: %v", err)
	}
	if srv.Transport != model.TransportStdio || srv.Command != "memmcp" {
		t.Fatalf("srv = %+v", srv)
	}
	if len(srv.Args) != 3 {
		t.Fatalf("args = %v", srv.Args)
	}
	if srv.Env["TOKEN"] != "x" || srv.Env["MEM_DB"] != "D:\\mem\\mem_go.db" {
		t.Fatalf("env = %v", srv.Env)
	}

	a.addID = "Bad Id"
	if _, err := a.parseAddForm(); err == nil {
		t.Fatal("非法 id 应报错")
	}

	a.addID = "gap"
	a.addTransIdx = 1
	a.addURL = ""
	if _, err := a.parseAddForm(); err == nil {
		t.Fatal("HTTP 缺 URL 应报错")
	}

	a.addURL = "127.0.0.1:8788"
	if _, err := a.parseAddForm(); err == nil {
		t.Fatal("URL 缺 scheme 应报错")
	}
}

func TestSaveGroup(t *testing.T) {
	a := newTestApp(t)
	a.groupID = "daily"
	a.groupName = "日常"
	a.groupMembers = []string{"mem-go"}
	a.saveGroup()

	groups, err := a.deps.Store.ListGroups()
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 1 || groups[0].ID != "daily" || groups[0].Name != "日常" || !groups[0].Enabled {
		t.Fatalf("groups = %+v", groups)
	}
	if a.groupFormErr != "" {
		t.Fatalf("groupFormErr = %q", a.groupFormErr)
	}
}

func TestAddMCPServerToLibraryFromForm(t *testing.T) {
	a := newTestApp(t)
	a.addID = "night-mem"
	a.addTransIdx = 0
	a.addCommand = "memmcp"
	a.addArgs = "-data D:\\mem"
	a.addEnabled = true

	srv, err := a.parseAddForm()
	if err != nil {
		t.Fatalf("parseAddForm: %v", err)
	}
	if _, err := a.deps.Store.AddMCPServerToLibrary(srv); err != nil {
		t.Fatalf("AddMCPServerToLibrary: %v", err)
	}
	servers, err := a.deps.Store.ListMCPServers("")
	if err != nil {
		t.Fatalf("ListMCPServers: %v", err)
	}
	found := false
	for _, s := range servers {
		if s.ID == "night-mem" {
			found = true
		}
	}
	if !found {
		t.Fatalf("库里没找到新条目：%+v", servers)
	}
}
