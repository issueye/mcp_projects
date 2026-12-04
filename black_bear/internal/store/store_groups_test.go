package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"blackbear/internal/model"
)

func newGroupStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return st
}

func TestGroupsPersistAndValidate(t *testing.T) {
	st := newGroupStore(t)

	if _, err := st.ListMCPServers(""); err != nil {
		t.Fatalf("ListMCPServers: %v", err)
	}
	if err := st.UpsertGroup(model.Group{ID: "Daily", Name: "日常", Members: []string{"mem-go"}}); err == nil {
		t.Fatal("UpsertGroup 应拒绝大写 id")
	}

	if err := st.UpsertGroup(model.Group{ID: "daily", Name: "日常", Members: []string{"mem-go", "MEM-GO", "design-kit"}, Enabled: true}); err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}
	groups, err := st.ListGroups()
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("组数 = %d", len(groups))
	}
	if groups[0].Name != "日常" || len(groups[0].Members) != 2 || !groups[0].Enabled {
		t.Fatalf("组内容不对: %+v", groups[0])
	}

	// 再写一次应覆盖而不是追加。
	if err := st.UpsertGroup(model.Group{ID: "daily", Name: "日常 v2", Members: []string{"mem-go"}}); err != nil {
		t.Fatalf("Upsert 覆盖: %v", err)
	}
	groups, _ = st.ListGroups()
	if len(groups) != 1 || groups[0].Name != "日常 v2" || len(groups[0].Members) != 1 {
		t.Fatalf("覆盖后 = %+v", groups)
	}

	if err := st.DeleteGroup("daily"); err != nil {
		t.Fatalf("DeleteGroup: %v", err)
	}
	if groups, _ = st.ListGroups(); len(groups) != 0 {
		t.Fatalf("删除后仍有组: %+v", groups)
	}
}

func TestExportGroupOnlyMembers(t *testing.T) {
	st := newGroupStore(t)
	for _, id := range []string{"mem-go", "design-kit", "other"} {
		if _, err := st.AddMCPServerToLibrary(model.MCPServer{ID: id, Transport: model.TransportStdio, Command: "x"}); err != nil {
			t.Fatalf("AddMCPServerToLibrary(%s): %v", id, err)
		}
	}
	if err := st.UpsertGroup(model.Group{ID: "daily", Name: "日常", Members: []string{"mem-go", "design-kit"}}); err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}

	dest := filepath.Join(filepath.Dir(st.Dir()), "group-export.json")
	n, err := st.ExportGroupMCP("daily", dest)
	if err != nil {
		t.Fatalf("ExportGroupMCP: %v", err)
	}
	if n != 2 {
		t.Fatalf("导出条数 = %d", n)
	}

	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("读导出文件: %v", err)
	}
	var out struct {
		Servers []model.MCPServer `json:"servers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析导出文件: %v", err)
	}
	if len(out.Servers) != 2 || out.Servers[0].ID != "mem-go" || out.Servers[1].ID != "design-kit" {
		t.Fatalf("导出内容 = %+v", out.Servers)
	}

	// 成员缺失时给出明确错误。
	if err := st.UpsertGroup(model.Group{ID: "bad", Members: []string{"nope"}}); err != nil {
		t.Fatalf("Upsert bad: %v", err)
	}
	if _, err := st.ExportGroupMCP("bad", dest); err == nil {
		t.Fatal("成员缺失应报错")
	}
}

func TestMergeMCPServerToFileKeepsOthers(t *testing.T) {
	st := newGroupStore(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	initial := `{"version":1,"servers":[{"id":"keep-me","transport":"stdio","command":"k"},{"id":"night-mem","transport":"stdio","command":"old","args":["a"]}]}`
	if err := os.WriteFile(path, []byte(initial), 0o644); err != nil {
		t.Fatalf("写初始文件: %v", err)
	}

	updated, err := st.MergeMCPServerToFile(model.MCPServer{
		ID: "night-mem", Transport: model.TransportStdio, Command: "new", Args: []string{"b"},
	}, path)
	if err != nil {
		t.Fatalf("MergeMCPServerToFile: %v", err)
	}
	if !updated {
		t.Fatal("同 id 应报告覆盖")
	}

	raw, _ := os.ReadFile(path)
	var out struct {
		Servers []model.MCPServer `json:"servers"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if len(out.Servers) != 2 {
		t.Fatalf("条目数 = %d", len(out.Servers))
	}
	var got model.MCPServer
	for _, s := range out.Servers {
		if s.ID == "night-mem" {
			got = s
		}
	}
	if got.Command != "new" {
		t.Fatalf("覆盖后的命令 = %q", got.Command)
	}

	// 备份文件存在。
	entries, _ := os.ReadDir(dir)
	if len(entries) < 2 {
		t.Fatalf("应存在备份文件，目录只有 %d 个文件", len(entries))
	}
}
