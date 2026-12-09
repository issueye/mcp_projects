package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"
	"blackbear/internal/scan"
)

// mustWrite 写一个测试文件，目录不存在就建。
func mustWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("写 %s: %v", path, err)
	}
}

// mustRead 读一个测试文件。
func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读 %s: %v", path, err)
	}
	return string(raw)
}

// trashFiles 列出回收目录里的全部文件。
func trashFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	root := filepath.Join(dir, TrashDirName)
	_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func TestRemoveMCPServerFromFile(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	file := filepath.Join(dir, "mcp.json")
	mustWrite(t, file, `{
  "version": 1,
  "servers": [
    {"id": "a", "transport": "stdio", "command": "a.exe"},
    {"id": "b", "transport": "http", "url": "http://x/mcp"}
  ]
}
`)

	if err := st.RemoveMCPServerFromFile("a", file); err != nil {
		t.Fatalf("RemoveMCPServerFromFile: %v", err)
	}

	servers, _, err := scan.ParseMCPFile(file)
	if err != nil {
		t.Fatalf("重新解析: %v", err)
	}
	if len(servers) != 1 || servers[0].ID != "b" {
		t.Fatalf("剩余 servers = %+v", servers)
	}

	backups, _ := filepath.Glob(file + ".bak-*")
	if len(backups) != 1 {
		t.Fatalf("应生成一个备份，实际 %v", backups)
	}

	// 不存在时给明确错误，不静默成功。
	if err := st.RemoveMCPServerFromFile("nope", file); err == nil {
		t.Fatal("移除不存在的 id 应报错")
	}
}

func TestDeleteMCPServerFromLibraryCleansGroups(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, id := range []string{"a", "b"} {
		if _, err := st.AddMCPServerToLibrary(model.MCPServer{
			ID: id, Transport: model.TransportStdio, Command: id + ".exe",
		}); err != nil {
			t.Fatalf("AddMCPServerToLibrary(%s): %v", id, err)
		}
	}
	if err := st.UpsertGroup(model.Group{ID: "daily", Members: []string{"a", "b"}}); err != nil {
		t.Fatalf("UpsertGroup: %v", err)
	}

	if err := st.DeleteMCPServerFromLibrary("a"); err != nil {
		t.Fatalf("DeleteMCPServerFromLibrary: %v", err)
	}

	servers, _ := st.ListMCPServers("")
	if len(servers) != 1 || servers[0].ID != "b" {
		t.Fatalf("库里剩余 = %+v", servers)
	}
	groups, _ := st.ListGroups()
	if len(groups) != 1 || len(groups[0].Members) != 1 || groups[0].Members[0] != "b" {
		t.Fatalf("组成员应只剩 b：%+v", groups)
	}
}

func TestDeleteSkillFromLibraryTrashesDir(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	src := filepath.Join(dir, "src", "pdf-tools")
	mustWrite(t, filepath.Join(src, "SKILL.md"), "---\nname: pdf-tools\ndescription: PDF\n---\n正文")
	if _, err := st.ImportSkillsFromDir(src); err != nil {
		t.Fatalf("ImportSkillsFromDir: %v", err)
	}

	libDir := filepath.Join(dir, SkillsDirName, "pdf-tools")
	if _, err := os.Stat(libDir); err != nil {
		t.Fatalf("导入后应有库内目录: %v", err)
	}

	if err := st.DeleteSkillFromLibrary("pdf-tools"); err != nil {
		t.Fatalf("DeleteSkillFromLibrary: %v", err)
	}

	skills, _ := st.ListSkills("")
	if len(skills) != 0 {
		t.Fatalf("库里应已空：%+v", skills)
	}
	if _, err := os.Stat(libDir); !os.IsNotExist(err) {
		t.Fatalf("库内目录应已删除，err=%v", err)
	}
	if got := trashFiles(t, dir); len(got) == 0 {
		t.Fatal("回收目录里应有 SKILL.md 副本")
	}
}

func TestDeleteSkillFileBacksUpThenRemoves(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	path := filepath.Join(dir, "outside", "SKILL.md")
	mustWrite(t, path, "---\nname: x\n---\n")

	trash, err := st.DeleteSkillFile(path)
	if err != nil {
		t.Fatalf("DeleteSkillFile: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("原文件应已删除，err=%v", err)
	}
	if mustRead(t, trash) == "" {
		t.Fatal("回收副本不应为空")
	}
	if !strings.Contains(trash, TrashDirName) {
		t.Fatalf("副本应在 trash 下：%s", trash)
	}
}

func TestWriteSkillFileBacksUpOldContent(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	path := filepath.Join(dir, "skills", "x", "SKILL.md")
	mustWrite(t, path, "old")

	trash, err := st.WriteSkillFile(path, []byte("new"))
	if err != nil {
		t.Fatalf("WriteSkillFile: %v", err)
	}
	if got := mustRead(t, path); got != "new" {
		t.Fatalf("写回内容 = %q", got)
	}
	if trash == "" || mustRead(t, trash) != "old" {
		t.Fatalf("旧内容应进回收站：%q", trash)
	}
}

func TestUpdateSkillMeta(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	src := filepath.Join(dir, "src", "x")
	mustWrite(t, filepath.Join(src, "SKILL.md"), "---\nname: x\ndescription: old\n---\n")
	if _, err := st.ImportSkillsFromDir(src); err != nil {
		t.Fatalf("ImportSkillsFromDir: %v", err)
	}
	if err := st.UpdateSkillMeta("x", "x", "new desc"); err != nil {
		t.Fatalf("UpdateSkillMeta: %v", err)
	}
	skills, _ := st.ListSkills("")
	if len(skills) != 1 || skills[0].Description != "new desc" {
		t.Fatalf("元信息未更新：%+v", skills)
	}
}

func TestDeleteBackupGuardsPath(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	backup := filepath.Join(dir, "library.json.bak-20261207-100000")
	mustWrite(t, backup, "{}")
	if err := st.DeleteBackup(backup); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("备份应已删除，err=%v", err)
	}

	// 数据目录外：拒绝。
	outside := filepath.Join(t.TempDir(), "x.bak-y")
	mustWrite(t, outside, "{}")
	if err := st.DeleteBackup(outside); err == nil {
		t.Fatal("数据目录外的路径应拒绝")
	}

	// 目录内但不是备份名：拒绝。
	plain := filepath.Join(dir, "library.json")
	mustWrite(t, plain, "{}")
	if err := st.DeleteBackup(plain); err == nil {
		t.Fatal("非备份文件应拒绝")
	}
}
