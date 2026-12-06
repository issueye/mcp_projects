package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestCollectSkillFiles 覆盖技能目录的递归列举：目录在前、子目录缩进、跳过 .git/node_modules。
func TestCollectSkillFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatalf("建 assets: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatalf("建 .git: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "node_modules", "pkg"), 0o755); err != nil {
		t.Fatalf("建 node_modules: %v", err)
	}
	write := func(rel string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatalf("写 %s: %v", rel, err)
		}
	}
	write("SKILL.md")
	write("notes.txt")
	write("assets/ref.md")
	write(".git/config")
	write("node_modules/pkg/index.js")

	files, err := collectSkillFiles(dir)
	if err != nil {
		t.Fatalf("collectSkillFiles: %v", err)
	}

	want := map[string]skillFileEntry{}
	for _, f := range files {
		if f.Note {
			continue
		}
		want[f.Rel] = f
	}
	for _, rel := range []string{"SKILL.md", "notes.txt", "assets", "assets/ref.md"} {
		if _, ok := want[rel]; !ok {
			t.Fatalf("缺少 %s；实际 %v", rel, files)
		}
	}
	if _, ok := want[".git/config"]; ok {
		t.Fatal(".git 应被跳过")
	}
	if _, ok := want["node_modules/pkg/index.js"]; ok {
		t.Fatal("node_modules 应被跳过")
	}
	if got := want["assets"].Depth; got != 0 {
		t.Fatalf("assets 的 depth = %d，期望 0", got)
	}
	if got := want["assets/ref.md"].Depth; got != 1 {
		t.Fatalf("assets/ref.md 的 depth = %d，期望 1", got)
	}
	if !want["assets"].Dir || want["assets/ref.md"].Dir {
		t.Fatal("目录/文件的 Dir 标记不对")
	}
}

// TestOpenSkillViewDefaultsAndSwitch 覆盖默认选中 SKILL.md、切换文件与二进制提示。
func TestOpenSkillViewDefaultsAndSwitch(t *testing.T) {
	a := newTestApp(t)
	dir := filepath.Dir(a.skills[0].Path)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("额外的参考资料"), 0o644); err != nil {
		t.Fatalf("写 notes.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.bin"), []byte{0x00, 0x01, 0x02}, 0o644); err != nil {
		t.Fatalf("写 blob.bin: %v", err)
	}

	a.openSkillView(a.skills[0])
	if !a.skillViewOpen {
		t.Fatal("openSkillView 应打开弹层")
	}
	if a.skillViewErr != "" {
		t.Fatalf("打开目录不该失败: %v", a.skillViewErr)
	}
	if a.skillViewSel != "SKILL.md" {
		t.Fatalf("默认应选中 SKILL.md，实际 %q", a.skillViewSel)
	}
	if a.skillViewMode != 0 {
		t.Fatalf("Markdown 默认应为视图模式，实际 %d", a.skillViewMode)
	}
	if !strings.Contains(a.skillViewText, "处理 PDF 的规范") ||
		!strings.Contains(a.skillViewText, "正文。") {
		t.Fatalf("SKILL.md 应显示原文（含 frontmatter 与正文）: %q", a.skillViewText)
	}

	a.loadSkillViewFile("notes.txt")
	if a.skillViewSel != "notes.txt" || a.skillViewText != "额外的参考资料" {
		t.Fatalf("切换文件失败: sel=%q text=%q", a.skillViewSel, a.skillViewText)
	}

	a.loadSkillViewFile("blob.bin")
	if !a.skillViewBinary || a.skillViewText != "" {
		t.Fatalf("二进制文件应只给提示: binary=%v text=%q", a.skillViewBinary, a.skillViewText)
	}
}

// TestSkillViewDialog 覆盖详情页入口与左右布局的渲染。
func TestSkillViewDialog(t *testing.T) {
	a := newTestApp(t)
	dir := filepath.Dir(a.skills[0].Path)
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("额外的参考资料"), 0o644); err != nil {
		t.Fatalf("写 notes.txt: %v", err)
	}
	a.activePage = pageSkill
	a.selectedSk = "pdf-tools"

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	if !tt.HasText("查看文件") {
		t.Fatalf("SKILL 详情应有「查看文件」;实际:%v", tt.Texts())
	}

	a.openSkillView(a.skills[0])
	tt.Frame()
	for _, want := range []string{"技能文件 · pdf-tools", "技能目录", "notes.txt", "SKILL.md"} {
		if !tt.HasText(want) {
			t.Fatalf("技能文件弹层应显示 %q;实际:%v", want, tt.Texts())
		}
	}

	// 点左侧文件应切换右侧内容。
	if err := tt.Click("notes.txt"); err != nil {
		t.Fatalf("点 notes.txt: %v", err)
	}
	tt.Frame()
	if a.skillViewSel != "notes.txt" {
		t.Fatalf("点击后应选中 notes.txt，实际 %q", a.skillViewSel)
	}
	if !tt.HasText("额外的参考资料") {
		t.Fatalf("右侧应显示 notes.txt 内容;实际:%v", tt.Texts())
	}
}

// TestSkillViewDirCollapse 覆盖目录树的折叠/展开：大目录默认折叠，
// 小目录自动展开；点击目录行切换。
func TestSkillViewDirCollapse(t *testing.T) {
	a := newTestApp(t)
	dir := filepath.Dir(a.skills[0].Path)

	if err := os.MkdirAll(filepath.Join(dir, "small"), 0o755); err != nil {
		t.Fatalf("建 small: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "small", "only.md"), []byte("x"), 0o644); err != nil {
		t.Fatalf("写 small/only.md: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bigdir"), 0o755); err != nil {
		t.Fatalf("建 bigdir: %v", err)
	}
	for i := 0; i < 25; i++ {
		name := filepath.Join(dir, "bigdir", fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatalf("写 %s: %v", name, err)
		}
	}

	a.activePage = pageSkill
	a.selectedSk = "pdf-tools"
	a.openSkillView(a.skills[0])
	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()

	if !tt.HasText("small") || !tt.HasText("only.md") {
		t.Fatalf("小目录应自动展开;实际:%v", tt.Texts())
	}
	if !tt.HasText("bigdir") {
		t.Fatalf("大目录行应可见;实际:%v", tt.Texts())
	}
	if tt.HasText("f00.txt") {
		t.Fatalf("大目录默认应折叠，不该显示子文件;实际:%v", tt.Texts())
	}

	if err := tt.Click("bigdir"); err != nil {
		t.Fatalf("点 bigdir: %v", err)
	}
	tt.Frame()
	if !tt.HasText("f00.txt") {
		t.Fatalf("展开后应显示子文件;实际:%v", tt.Texts())
	}

	if err := tt.Click("bigdir"); err != nil {
		t.Fatalf("再次点 bigdir: %v", err)
	}
	tt.Frame()
	if tt.HasText("f00.txt") {
		t.Fatalf("再次点击应折叠;实际:%v", tt.Texts())
	}
}

// TestMarkdownPreviewText 覆盖 frontmatter 剥离与无 frontmatter 的普通 Markdown。
func TestMarkdownPreviewText(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{
			name: "frontmatter",
			in:   "---\nname: demo\ndescription: 说明\n---\n\n# 标题\n\n正文\n",
			want: "\n# 标题\n\n正文\n",
		},
		{
			name: "bom",
			in:   "\uFEFF---\nname: demo\n---\n正文\n",
			want: "正文\n",
		},
		{name: "无 frontmatter", in: "# 标题\n正文\n", want: "# 标题\n正文\n"},
		{name: "未闭合", in: "---\nname: demo\n正文\n", want: "---\nname: demo\n正文\n"},
	}
	for _, tc := range cases {
		if got := markdownPreviewText(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestSkillViewMarkdownToggle 覆盖 Markdown 的「视图 / 源码」切换：
// 视图里 ** 标记被吃掉，源码里原样显示。
func TestSkillViewMarkdownToggle(t *testing.T) {
	a := newTestApp(t)
	path := a.skills[0].Path
	content := "---\nname: pdf-tools\ndescription: 处理 PDF 的规范\n---\n\n# 步骤\n\n**加粗文本**\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 SKILL.md: %v", err)
	}
	a.activePage = pageSkill
	a.selectedSk = "pdf-tools"

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	a.openSkillView(a.skills[0])
	tt.Frame()

	if tt.HasText("**加粗文本**") {
		t.Fatalf("默认视图不该显示 Markdown 标记;实际:%v", tt.Texts())
	}
	if !tt.HasText("加粗文本") {
		t.Fatalf("视图应显示加粗后的文本;实际:%v", tt.Texts())
	}
	if tt.HasText("name: pdf-tools") {
		t.Fatalf("渲染视图不该显示 frontmatter;实际:%v", tt.Texts())
	}

	if err := tt.Click("源码"); err != nil {
		t.Fatalf("点「源码」: %v", err)
	}
	tt.Frame()
	if a.skillViewMode != 1 {
		t.Fatalf("应切到源码模式，实际 %d", a.skillViewMode)
	}
	if !tt.HasText("**加粗文本**") {
		t.Fatalf("源码视图应显示原始标记;实际:%v", tt.Texts())
	}
	if !tt.HasText("name: pdf-tools") {
		t.Fatalf("源码视图应显示 frontmatter;实际:%v", tt.Texts())
	}

	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("预览"); err != nil {
		t.Fatalf("点「预览」: %v", err)
	}
	tt.Frame()
	if a.skillViewMode != 0 || tt.HasText("**加粗文本**") {
		t.Fatalf("应切回渲染视图（mode=%d）:%v", a.skillViewMode, tt.Texts())
	}
}
