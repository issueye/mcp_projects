package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录 %s 失败: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 %s 失败: %v", path, err)
	}
}

// newStore 在临时目录开一个库,绝不碰用户真实数据目录。
func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	return s
}

// sampleMCPJSON 是一份合法的 mcp.json,含 stdio 与 http 两条。
const sampleMCPJSON = `{"version":1,"servers":[
  {"id":"mem-go","transport":"stdio","command":"memmcp","args":["-data","x"],"env":{"K":"V"},"enabled":true},
  {"id":"browser-use","transport":"http","url":"http://127.0.0.1:8766/mcp","enabled":false}
]}`

// writeSampleSkill 在 dir/<id>/SKILL.md 写一个合法 skill,返回 SKILL.md 路径。
func writeSampleSkill(t *testing.T, dir, id, name, desc string) string {
	t.Helper()
	content := "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + strings.Repeat("正文内容。", 10) + "\n"
	path := filepath.Join(dir, id, "SKILL.md")
	writeFile(t, path, content)
	return path
}

// TestImportMCPServersFromFile 覆盖导入 mcp.json 的基本路径:新增 + 再导入变成更新。
func TestImportMCPServersFromFile(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	mcpPath := filepath.Join(dir, "mcp.json")
	writeFile(t, mcpPath, sampleMCPJSON)

	res, err := s.ImportMCPServersFromFile(mcpPath)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if res.Added != 2 || res.Updated != 0 {
		t.Fatalf("首次导入应新增 2 条,实际 added=%d updated=%d", res.Added, res.Updated)
	}
	if len(res.Issues) != 0 {
		t.Fatalf("合法文件不该有 issue,实际: %+v", res.Issues)
	}

	got, err := s.ListMCPServers("")
	if err != nil {
		t.Fatalf("ListMCPServers 失败: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("库里应有 2 条,实际 %d", len(got))
	}

	// 库里来源应标为 library,且不带来源文件。
	for _, m := range got {
		if m.SourceKind != model.SourceKindLibrary {
			t.Fatalf("库里条目 SourceKind 应为 library,实际 %q", m.SourceKind)
		}
		if m.SourceFile != "" {
			t.Fatalf("库里条目不该带 SourceFile,实际 %q", m.SourceFile)
		}
	}

	// 再导入同一文件 → 全部算更新。
	res, err = s.ImportMCPServersFromFile(mcpPath)
	if err != nil {
		t.Fatalf("二次导入失败: %v", err)
	}
	if res.Added != 0 || res.Updated != 2 {
		t.Fatalf("二次导入应更新 2 条,实际 added=%d updated=%d", res.Added, res.Updated)
	}
}

// TestImportMCPServersFromFileBadJSON 覆盖坏 JSON:库不该被写坏,且错误带路径。
func TestImportMCPServersFromFileBadJSON(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	writeFile(t, bad, `{"version":1,"servers":[{"id":"x"`)

	_, err := s.ImportMCPServersFromFile(bad)
	if err == nil {
		t.Fatal("坏 JSON 应返回错误")
	}
	if !strings.Contains(err.Error(), bad) {
		t.Fatalf("错误应包含路径 %s,实际: %v", bad, err)
	}

	// 库文件本身不该被破坏。
	lib, err := s.Load()
	if err != nil {
		t.Fatalf("库不该被坏的导入破坏: %v", err)
	}
	if len(lib.MCPServers) != 0 {
		t.Fatalf("坏导入不该写进任何条目,实际 %d", len(lib.MCPServers))
	}
}

// TestImportSkillsFromDir 覆盖导入 skill 目录:正文复制进库、元信息入库。
func TestImportSkillsFromDir(t *testing.T) {
	s := newStore(t)
	src := t.TempDir()
	writeSampleSkill(t, src, "pdf-tools", "pdf-tools", "处理 PDF")
	writeSampleSkill(t, src, "git-hygiene", "git-hygiene", "提交规范")

	// 技能目录带附件：references / scripts / assets / templates。
	assets := map[string]string{
		"references/guide.md": "参考资料",
		"scripts/split.ps1":   "Write-Host split",
		"assets/logo.txt":     "logo-bytes",
		"templates/page.html": "<html>page</html>",
	}
	for rel, content := range assets {
		writeFile(t, filepath.Join(src, "pdf-tools", filepath.FromSlash(rel)), content)
	}
	// .git 与 node_modules 不该被复制进库。
	writeFile(t, filepath.Join(src, "pdf-tools", ".git", "config"), "git")
	writeFile(t, filepath.Join(src, "pdf-tools", "node_modules", "x", "index.js"), "js")

	res, err := s.ImportSkillsFromDir(src)
	if err != nil {
		t.Fatalf("导入 skill 目录失败: %v", err)
	}
	if res.Added != 2 {
		t.Fatalf("应新增 2 个 skill,实际 added=%d updated=%d", res.Added, res.Updated)
	}

	skills, err := s.ListSkills("")
	if err != nil {
		t.Fatalf("ListSkills 失败: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("库里应有 2 个 skill,实际 %d", len(skills))
	}

	// 库内实体文件必须存在,正文能读出来。
	body, err := s.ReadSkillBody("pdf-tools")
	if err != nil {
		t.Fatalf("读库内正文失败: %v", err)
	}
	if !strings.Contains(body, "正文内容") {
		t.Fatalf("库内正文不对: %q", body)
	}

	// 整个技能目录都进库，不只 SKILL.md。
	libSkillDir := filepath.Join(s.Dir(), SkillsDirName, "pdf-tools")
	for rel, want := range assets {
		path := filepath.Join(libSkillDir, filepath.FromSlash(rel))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("库内缺少附件 %s: %v", rel, err)
		}
		if string(raw) != want {
			t.Fatalf("库内附件 %s 内容不对: %q", rel, raw)
		}
	}
	for _, rel := range []string{".git/config", "node_modules/x/index.js"} {
		if _, err := os.Stat(filepath.Join(libSkillDir, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Fatalf("%s 不该被复制进库", rel)
		}
	}

	// 在源目录改内容后再导入 → 算更新,且库内正文跟着变。
	updated := filepath.Join(src, "pdf-tools", "SKILL.md")
	writeFile(t, updated, "---\nname: pdf-tools\ndescription: 处理 PDF(新)\n---\n"+"新正文"+strings.Repeat("内容。", 20)+"\n")
	writeFile(t, filepath.Join(src, "pdf-tools", "references", "guide.md"), "参考资料(新)")

	res, err = s.ImportSkillsFromDir(src)
	if err != nil {
		t.Fatalf("二次导入失败: %v", err)
	}
	if res.Updated < 1 {
		t.Fatalf("改过的 skill 应计入 updated,实际 added=%d updated=%d", res.Added, res.Updated)
	}

	body, err = s.ReadSkillBody("pdf-tools")
	if err != nil {
		t.Fatalf("读库内正文失败: %v", err)
	}
	if !strings.Contains(body, "新正文") {
		t.Fatalf("库内正文未更新: %q", body)
	}
	newRaw, err := os.ReadFile(filepath.Join(libSkillDir, "references", "guide.md"))
	if err != nil {
		t.Fatalf("读更新后的附件失败: %v", err)
	}
	if string(newRaw) != "参考资料(新)" {
		t.Fatalf("附件未随二次导入更新: %q", newRaw)
	}
}

// TestExportMCPFile 覆盖导出 mcp.json:格式为 {"version":1,"servers":[...]},不带运行时字段。
func TestExportMCPFile(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "in.json"), sampleMCPJSON)
	if _, err := s.ImportMCPServersFromFile(filepath.Join(dir, "in.json")); err != nil {
		t.Fatalf("导入失败: %v", err)
	}

	out := filepath.Join(dir, "out.json")
	n, err := s.ExportMCPFile(out)
	if err != nil {
		t.Fatalf("导出失败: %v", err)
	}
	if n != 2 {
		t.Fatalf("应导出 2 条,实际 %d", n)
	}

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("读导出文件失败: %v", err)
	}
	var doc struct {
		Version int               `json:"version"`
		Servers []model.MCPServer `json:"servers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("导出内容不是合法 JSON: %v", err)
	}
	if doc.Version != 1 {
		t.Fatalf("version 应为 1,实际 %d", doc.Version)
	}
	if len(doc.Servers) != 2 {
		t.Fatalf("servers 应有 2 条,实际 %d", len(doc.Servers))
	}
	// 运行时字段不该出现在导出文件里:检查原始文本里没有对应键。
	for _, banned := range []string{"sourceFile", "sourceKind"} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("导出文件不该包含 %q: %s", banned, raw)
		}
	}
}

// TestExportMCPFileBacksUpOld 覆盖"导出也备份旧文件"。
func TestExportMCPFileBacksUpOld(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "in.json"), sampleMCPJSON)
	if _, err := s.ImportMCPServersFromFile(filepath.Join(dir, "in.json")); err != nil {
		t.Fatalf("导入失败: %v", err)
	}

	out := filepath.Join(dir, "out.json")
	writeFile(t, out, `{"servers":[]}`) // 已存在,导出前应被备份

	if _, err := s.ExportMCPFile(out); err != nil {
		t.Fatalf("导出失败: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	backups := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), "out.json.bak-") {
			backups++
		}
	}
	if backups == 0 {
		t.Fatalf("导出到已存在文件时应产生 .bak 备份,实际目录内容: %v", names(entries))
	}
}

// TestExportSkill 覆盖导出 skill 到目标目录。
func TestExportSkill(t *testing.T) {
	s := newStore(t)
	src := t.TempDir()
	writeSampleSkill(t, src, "pdf-tools", "pdf-tools", "处理 PDF")
	writeFile(t, filepath.Join(src, "pdf-tools", "references", "guide.md"), "参考资料")
	writeFile(t, filepath.Join(src, "pdf-tools", "scripts", "split.ps1"), "Write-Host split")
	if _, err := s.ImportSkillsFromDir(src); err != nil {
		t.Fatalf("导入失败: %v", err)
	}

	destRoot := t.TempDir()
	dest, err := s.ExportSkill("pdf-tools", destRoot)
	if err != nil {
		t.Fatalf("导出 skill 失败: %v", err)
	}
	want := filepath.Join(destRoot, "pdf-tools", "SKILL.md")
	if filepath.Clean(dest) != filepath.Clean(want) {
		t.Fatalf("导出路径应为 %s,实际 %s", want, dest)
	}

	raw, err := os.ReadFile(dest)
	if err != nil {
		t.Fatalf("读导出 skill 失败: %v", err)
	}
	if !strings.Contains(string(raw), "description: 处理 PDF") {
		t.Fatalf("导出内容不对: %s", raw)
	}
	for rel, want := range map[string]string{
		"references/guide.md": "参考资料",
		"scripts/split.ps1":   "Write-Host split",
	} {
		path := filepath.Join(destRoot, "pdf-tools", filepath.FromSlash(rel))
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("导出后缺少附件 %s: %v", rel, err)
		}
		if string(raw) != want {
			t.Fatalf("导出附件 %s 内容不对: %q", rel, raw)
		}
	}

	// 导出不存在的 id 应报错而非静默。
	if _, err := s.ExportSkill("nope", destRoot); err == nil {
		t.Fatal("导出不存在的 skill 应返回错误")
	}
}

// TestRoundTripConsistency 覆盖验收④:导入 → 导出 → 再导入,
// mcpServers 与 skills 的 id/name/description 集合必须完全一致。
func TestRoundTripConsistency(t *testing.T) {
	stage1 := t.TempDir()
	s1, err := Open(stage1)
	if err != nil {
		t.Fatalf("Open stage1 失败: %v", err)
	}

	src := t.TempDir()
	mcpPath := filepath.Join(src, "mcp.json")
	writeFile(t, mcpPath, sampleMCPJSON)
	if _, err := s1.ImportMCPServersFromFile(mcpPath); err != nil {
		t.Fatalf("stage1 导入 mcp 失败: %v", err)
	}

	skillSrc := filepath.Join(src, "skills")
	writeSampleSkill(t, skillSrc, "pdf-tools", "pdf-tools", "处理 PDF")
	writeSampleSkill(t, skillSrc, "git-hygiene", "git-hygiene", "提交规范")
	if _, err := s1.ImportSkillsFromDir(skillSrc); err != nil {
		t.Fatalf("stage1 导入 skill 失败: %v", err)
	}

	// 阶段一基准集合。
	baseServers, err := s1.ListMCPServers("")
	if err != nil {
		t.Fatalf("stage1 列 mcp 失败: %v", err)
	}
	baseSkills, err := s1.ListSkills("")
	if err != nil {
		t.Fatalf("stage1 列 skill 失败: %v", err)
	}
	if len(baseServers) != 2 || len(baseSkills) != 2 {
		t.Fatalf("基准应有 2 个 mcp / 2 个 skill,实际 %d / %d", len(baseServers), len(baseSkills))
	}

	// 导出到外部目录。
	exportDir := t.TempDir()
	exportedMCP := filepath.Join(exportDir, "mcp.json")
	if _, err := s1.ExportMCPFile(exportedMCP); err != nil {
		t.Fatalf("导出 mcp 失败: %v", err)
	}
	exportedSkills := filepath.Join(exportDir, "skills")
	for _, sk := range baseSkills {
		if _, err := s1.ExportSkill(sk.ID, exportedSkills); err != nil {
			t.Fatalf("导出 skill %s 失败: %v", sk.ID, err)
		}
	}

	// 换一个全新库再导入导出产物。
	stage2 := t.TempDir()
	s2, err := Open(stage2)
	if err != nil {
		t.Fatalf("Open stage2 失败: %v", err)
	}
	if _, err := s2.ImportMCPServersFromFile(exportedMCP); err != nil {
		t.Fatalf("stage2 导入 mcp 失败: %v", err)
	}
	if _, err := s2.ImportSkillsFromDir(exportedSkills); err != nil {
		t.Fatalf("stage2 导入 skill 失败: %v", err)
	}

	gotServers, err := s2.ListMCPServers("")
	if err != nil {
		t.Fatalf("stage2 列 mcp 失败: %v", err)
	}
	gotSkills, err := s2.ListSkills("")
	if err != nil {
		t.Fatalf("stage2 列 skill 失败: %v", err)
	}

	// 比对 id 集合。
	if !sameSet(idSet(baseServers), idSet(gotServers)) {
		t.Fatalf("往返后 MCP id 集合不一致:\n  基准: %v\n  往返: %v", keys(idSet(baseServers)), keys(idSet(gotServers)))
	}

	// 比对 skill 的 id/name/description 三元组集合。
	if !sameSet(skillMetaSet(baseSkills), skillMetaSet(gotSkills)) {
		t.Fatalf("往返后 skill 元信息集合不一致:\n  基准: %v\n  往返: %v",
			keys(skillMetaSet(baseSkills)), keys(skillMetaSet(gotSkills)))
	}

	// 正文也必须一致(导出复制的是全文)。
	for _, sk := range baseSkills {
		want, err := s1.ReadSkillBody(sk.ID)
		if err != nil {
			t.Fatalf("stage1 读正文失败: %v", err)
		}
		got, err := s2.ReadSkillBody(sk.ID)
		if err != nil {
			t.Fatalf("stage2 读正文失败: %v", err)
		}
		if want != got {
			t.Fatalf("skill %s 正文往返不一致:\n  基准: %q\n  往返: %q", sk.ID, want, got)
		}
	}
}

// TestLoadMissingLibraryReturnsEmpty 覆盖首次启动无 library.json。
func TestLoadMissingLibraryReturnsEmpty(t *testing.T) {
	s := newStore(t)
	lib, err := s.Load()
	if err != nil {
		t.Fatalf("库不存在时 Load 不该报错: %v", err)
	}
	if lib.Version != Version {
		t.Fatalf("Version = %d, 期望 %d", lib.Version, Version)
	}
	if len(lib.MCPServers) != 0 || len(lib.Skills) != 0 {
		t.Fatalf("空库不该有条目: %+v", lib)
	}
}

// TestLoadBrokenLibraryReportsPath 覆盖坏库文件的可自纠错误。
func TestLoadBrokenLibraryReportsPath(t *testing.T) {
	s := newStore(t)
	writeFile(t, s.Path(), "{not json")

	_, err := s.Load()
	if err == nil {
		t.Fatal("坏库文件应报错")
	}
	if !strings.Contains(err.Error(), s.Path()) {
		t.Fatalf("错误应包含库路径 %s,实际: %v", s.Path(), err)
	}
}

// TestSaveBacksUpOldLibrary 覆盖"库写操作先备份旧文件"。
func TestSaveBacksUpOldLibrary(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "in.json"), sampleMCPJSON)
	if _, err := s.ImportMCPServersFromFile(filepath.Join(dir, "in.json")); err != nil {
		t.Fatalf("首次导入失败: %v", err)
	}

	// 第一次导入时库还不存在,不会有 bak;再导一次就会备份。
	if _, err := s.ImportMCPServersFromFile(filepath.Join(dir, "in.json")); err != nil {
		t.Fatalf("二次导入失败: %v", err)
	}

	st, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats 失败: %v", err)
	}
	if st.Backups < 1 {
		t.Fatalf("二次写库应产生至少 1 个备份,实际 %d", st.Backups)
	}
	if st.MCPServers != 2 {
		t.Fatalf("Stats.MCPServers = %d, 期望 2", st.MCPServers)
	}
}

// TestListFiltersByPrefix 覆盖 id 前缀过滤(bb_mcp_list / bb_skill_list 要用)。
func TestListFiltersByPrefix(t *testing.T) {
	s := newStore(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "in.json"), sampleMCPJSON)
	if _, err := s.ImportMCPServersFromFile(filepath.Join(dir, "in.json")); err != nil {
		t.Fatalf("导入失败: %v", err)
	}

	got, err := s.ListMCPServers("mem")
	if err != nil {
		t.Fatalf("ListMCPServers 失败: %v", err)
	}
	if len(got) != 1 || got[0].ID != "mem-go" {
		t.Fatalf("前缀 mem 应只命中 mem-go,实际: %+v", got)
	}

	// 前缀不区分大小写。
	got, err = s.ListMCPServers("MEM")
	if err != nil {
		t.Fatalf("ListMCPServers 失败: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("前缀应不区分大小写,实际命中 %d 条", len(got))
	}
}

func sameSet(a, b map[string]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func keys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func names(entries []os.DirEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestBackupsIncludesSkillCopies 覆盖备份清单:库备份在顶层,skill 备份在
// skills/<id>/ 下一层 —— 只数顶层会让"备份数"少算,用户看到备份却数不到。
func TestBackupsIncludesSkillCopies(t *testing.T) {
	s := newStore(t)

	writeFile(t, filepath.Join(s.Dir(), "library.json.bak-20260101-000000"), "{}")
	writeFile(t, filepath.Join(s.Dir(), "skills", "pdf-tools", "SKILL.md.bak-20260101-000001"), "x")
	// 附件在子目录里，嵌套备份也要被数到。
	writeFile(t, filepath.Join(s.Dir(), "skills", "pdf-tools", "references", "guide.md.bak-20260101-000002"), "y")

	backups, err := s.Backups()
	if err != nil {
		t.Fatalf("Backups: %v", err)
	}
	if len(backups) != 3 {
		t.Fatalf("应有 3 条备份(库 + skill + 嵌套附件),实际 %d: %+v", len(backups), backups)
	}
	seen := map[string]bool{}
	for _, b := range backups {
		seen[filepath.Base(b.Path)] = true
		if b.Size <= 0 {
			t.Errorf("备份 %s 的大小应 > 0", b.Path)
		}
	}
	for _, name := range []string{
		"library.json.bak-20260101-000000",
		"SKILL.md.bak-20260101-000001",
		"guide.md.bak-20260101-000002",
	} {
		if !seen[name] {
			t.Fatalf("备份清单缺少 %s: %v", name, seen)
		}
	}

	st, err := s.Stats()
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if st.Backups != 3 {
		t.Fatalf("Stats.Backups 应与 Backups() 一致 = 3,实际 %d", st.Backups)
	}
}

// idSet 把 MCP 列表压成 id 集合(小写),供往返一致性断言用。
// 只有断言用得上,所以留在测试文件里,不占生产代码的导出面。
func idSet(servers []model.MCPServer) map[string]struct{} {
	out := make(map[string]struct{}, len(servers))
	for _, m := range servers {
		out[strings.ToLower(m.ID)] = struct{}{}
	}
	return out
}

// skillMetaSet 把 skill 压成 "id|name|description" 集合,供往返一致性断言用。
func skillMetaSet(skills []model.Skill) map[string]struct{} {
	out := make(map[string]struct{}, len(skills))
	for _, sk := range skills {
		out[strings.ToLower(sk.ID)+"|"+sk.Name+"|"+sk.Description] = struct{}{}
	}
	return out
}
