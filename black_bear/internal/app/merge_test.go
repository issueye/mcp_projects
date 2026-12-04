package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"

	"github.com/egoist/mygo/ui"
)

// writeTestSkill 造一个合法的 SKILL.md（目录名即 id）。
func writeTestSkill(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	body := "---\nname: extra-skill\ndescription: 测试用 skill\n---\n" + strings.Repeat("正文。", 20)
	return os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644)
}

// TestMergeLibraryServers 守住"导入了却看不到"的修复：库里独有的条目要补进列表，
// 同 id 时以扫描到的文件来源为准，并标上 SourceKind=library。
func TestMergeLibraryServers(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.deps.Store.AddMCPServerToLibrary(model.MCPServer{
		ID: "night-mem", Transport: model.TransportStdio, Command: "memmcp",
	}); err != nil {
		t.Fatalf("AddMCPServerToLibrary: %v", err)
	}
	// 文件来源里已有一条 mem-go；库里再放一条同 id 的，应保留文件来源。
	if _, err := a.deps.Store.AddMCPServerToLibrary(model.MCPServer{
		ID: "mem-go", Transport: model.TransportStdio, Command: "memmcp",
	}); err != nil {
		t.Fatalf("Add mem-go: %v", err)
	}
	a.mergeLibrary()

	if len(a.servers) != 2 {
		t.Fatalf("合并后 MCP 数 = %d", len(a.servers))
	}
	for _, s := range a.servers {
		if s.ID == "night-mem" && s.SourceKind != model.SourceKindLibrary {
			t.Fatalf("库条目应标 library: %+v", s)
		}
		if s.ID == "mem-go" && s.SourceKind != model.SourceKindFile {
			t.Fatalf("同 id 应以文件来源为准: %+v", s)
		}
	}

	// 页面应能画出来（nav 计数与列表都用合并后的切片）。
	a.activePage = pageMCP
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("night-mem") {
		t.Fatalf("MCP 页应显示库里的条目；实际：%v", tt.Texts())
	}
}

// TestMergeLibrarySkills 覆盖 SKILL 页：导入到库的 skill 也要出现在列表里。
func TestMergeLibrarySkills(t *testing.T) {
	a := newTestApp(t)
	dir := t.TempDir()
	skillDir := dir + "\\extra-skill"
	if err := writeTestSkill(skillDir); err != nil {
		t.Fatalf("写测试 skill: %v", err)
	}
	if _, err := a.deps.Store.ImportSkillsFromDir(dir); err != nil {
		t.Fatalf("ImportSkillsFromDir: %v", err)
	}
	a.mergeLibrary()

	found := false
	for _, s := range a.skills {
		if s.ID == "extra-skill" {
			found = true
			if s.SourceKind != model.SourceKindLibrary {
				t.Fatalf("库 skill 应标 library: %+v", s)
			}
		}
	}
	if !found {
		t.Fatalf("合并后 skills 里没有 extra-skill: %+v", a.skills)
	}

	a.activePage = pageSkill
	a.selectedSk = "extra-skill"
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("extra-skill") {
		t.Fatalf("SKILL 页应显示库里的 skill；实际：%v", tt.Texts())
	}
}
