package app

import (
	"strings"
	"testing"

	"blackbear/internal/store"

	"github.com/egoist/mygo/ui"
)

// TestSkillPageImportEntry 守住 SKILL 页的「导入技能」入口（选目录导入自建库）。
func TestSkillPageImportEntry(t *testing.T) {
	a := newTestApp(t)
	a.activePage = pageSkill
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("导入技能") {
		t.Fatalf("SKILL 页应有「导入技能」按钮;实际:%v", tt.Texts())
	}
}

// TestEmptySkillPageHasImport 空 SKILL 页也要能直接选目录导入，而不是只能去设置页/库页。
func TestEmptySkillPageHasImport(t *testing.T) {
	a := newEmptyApp(t)
	a.activePage = pageSkill
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("导入技能目录") {
		t.Fatalf("空 SKILL 页应有「导入技能目录」;实际:%v", tt.Texts())
	}
	if tt.HasText("去库页导入") {
		t.Fatalf("空状态不该再把用户推去库页;实际:%v", tt.Texts())
	}
}

// TestAfterImportNoSkills 选错目录时给出明确提示，而不是"新增 0,更新 0"。
func TestAfterImportNoSkills(t *testing.T) {
	a := newTestApp(t)
	a.afterImport("SKILL", `C:\empty\dir`, store.ImportResult{}, nil)
	if !strings.Contains(a.notice, "没有找到可导入的 SKILL") {
		t.Fatalf("空导入提示不对: %q", a.notice)
	}
}
