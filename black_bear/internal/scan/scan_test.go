package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/config"
	"blackbear/internal/model"
)

func hasCode(issues []model.Issue, code string) bool {
	for _, it := range issues {
		if it.Code == code {
			return true
		}
	}
	return false
}

// writeFile 是测试里的小工具:建父目录 + 写文件。
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("建目录 %s 失败: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写 %s 失败: %v", path, err)
	}
}

// TestParseMCPFileNormal 覆盖验收②"mcp.json 正常":标准 {"version":1,"servers":[...]}。
func TestParseMCPFileNormal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{
  "version": 1,
  "servers": [
    {"id": "mem-go", "transport": "stdio", "command": "memmcp", "args": ["-data", "/tmp"], "env": {"K":"V"}, "enabled": true},
    {"id": "browser-use", "transport": "http", "url": "http://127.0.0.1:8766/mcp", "enabled": false}
  ]
}`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("正常文件不该报错: %v", err)
	}
	if len(issues) != 0 {
		t.Fatalf("正常文件不该有 issue,实际: %+v", issues)
	}
	if len(servers) != 2 {
		t.Fatalf("应解析出 2 条,实际 %d", len(servers))
	}
	if servers[0].ID != "mem-go" || servers[0].Transport != model.TransportStdio {
		t.Fatalf("第一条解析不对: %+v", servers[0])
	}
	if servers[0].Command != "memmcp" || len(servers[0].Args) != 2 || servers[0].Env["K"] != "V" {
		t.Fatalf("stdio 字段解析不对: %+v", servers[0])
	}
	if servers[0].Enabled == nil || !*servers[0].Enabled {
		t.Fatalf("enabled 应为 true")
	}
	if servers[1].Enabled == nil || *servers[1].Enabled {
		t.Fatalf("enabled 应为 false(要能区分未写与显式 false)")
	}
	if servers[1].URL != "http://127.0.0.1:8766/mcp" {
		t.Fatalf("url 解析不对: %q", servers[1].URL)
	}
	// 来源字段必须被填上,且是绝对路径。
	if !filepath.IsAbs(servers[0].SourceFile) {
		t.Fatalf("SourceFile 必须绝对化,实际 %q", servers[0].SourceFile)
	}
	if servers[0].SourceKind != model.SourceKindFile {
		t.Fatalf("SourceKind 应为 file,实际 %q", servers[0].SourceKind)
	}
	if servers[0].SourceFile != filepath.Clean(path) {
		t.Fatalf("SourceFile = %q, 期望 %q", servers[0].SourceFile, filepath.Clean(path))
	}
}

// TestParseMCPFileBrokenJSON 覆盖验收②"坏 JSON":语法坏是硬错误。
func TestParseMCPFileBrokenJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{"version":1, "servers": [ {"id": "x" `)

	_, _, err := ParseMCPFile(path)
	if err == nil {
		t.Fatal("坏 JSON 应当返回错误")
	}
	if !strings.Contains(err.Error(), path) {
		t.Fatalf("错误信息应包含文件路径 %s,实际: %v", path, err)
	}
}

// TestParseMCPFileMissingFile 覆盖文件不存在时的可自纠错误。
func TestParseMCPFileMissingFile(t *testing.T) {
	dir := t.TempDir()
	_, _, err := ParseMCPFile(filepath.Join(dir, "nope.json"))
	if err == nil {
		t.Fatal("文件不存在应返回错误")
	}
	if !strings.Contains(err.Error(), "nope.json") {
		t.Fatalf("错误信息应包含文件名,实际: %v", err)
	}
}

// TestParseMCPFileMissingID 覆盖验收②"缺 id":记 error issue 并跳过该条,
// 同文件其他条不受影响。
func TestParseMCPFileMissingID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{"version":1,"servers":[
		{"id":"good","transport":"stdio","command":"x"},
		{"transport":"stdio","command":"y"}
	]}`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("缺 id 不该让整个文件失败: %v", err)
	}
	if len(servers) != 1 || servers[0].ID != "good" {
		t.Fatalf("应只保留有 id 的那条,实际: %+v", servers)
	}
	if !hasCode(issues, CodeMCPMissingID) {
		t.Fatalf("应报 %s,实际: %+v", CodeMCPMissingID, issues)
	}
	for _, it := range issues {
		if it.Code == CodeMCPMissingID && it.Level != model.LevelError {
			t.Fatalf("%s 应为 error,实际 %s", CodeMCPMissingID, it.Level)
		}
	}
}

// TestParseMCPFileBadTransport 覆盖验收②"transport 非法":只认四种取值。
func TestParseMCPFileBadTransport(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{"version":1,"servers":[
		{"id":"bad","transport":"websocket","command":"x"},
		{"id":"ok","transport":"streamable-http","url":"http://x/mcp"},
		{"id":"sse","transport":"sse","url":"http://x/sse"}
	]}`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("解析不该硬失败: %v", err)
	}
	if !hasCode(issues, CodeMCPBadTransport) {
		t.Fatalf("websocket 应报 %s,实际: %+v", CodeMCPBadTransport, issues)
	}
	if len(servers) != 2 {
		t.Fatalf("应保留 2 条合法 transport,实际 %d: %+v", len(servers), servers)
	}
	for _, s := range servers {
		if s.ID == "bad" {
			t.Fatalf("非法 transport 的条目应被跳过,实际仍在: %+v", s)
		}
	}
}

// TestParseMCPFileServersAsMap 覆盖验收②"servers 为 map 变体":id 从 map 键补。
func TestParseMCPFileServersAsMap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{"version":1,"servers":{
		"alpha": {"transport":"stdio","command":"a"},
		"beta":  {"id":"explicit","transport":"http","url":"http://x/mcp"}
	}}`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("map 变体解析失败: %v", err)
	}
	if len(issues) != 0 {
		t.Fatalf("map 变体不该产生 issue,实际: %+v", issues)
	}
	if len(servers) != 2 {
		t.Fatalf("应解析出 2 条,实际 %d: %+v", len(servers), servers)
	}
	// 排序保证 alpha 在前。
	if servers[0].ID != "alpha" {
		t.Fatalf("map 键应补成 id,实际第一条 %q", servers[0].ID)
	}
	if servers[1].ID != "explicit" {
		t.Fatalf("条目自带 id 时应优先用自己的 id,实际 %q", servers[1].ID)
	}
}

// TestParseMCPFileTopLevelArray 覆盖"顶层直接是数组"的变体。
func TestParseMCPFileTopLevelArray(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `[
		{"id":"one","transport":"stdio","command":"cmd"},
		{"id":"two","transport":"sse","url":"http://x/sse"}
	]`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("顶层数组解析失败: %v", err)
	}
	if len(servers) != 2 {
		t.Fatalf("应解析出 2 条,实际 %d", len(servers))
	}
	if len(issues) != 0 {
		t.Fatalf("不该有 issue,实际: %+v", issues)
	}
}

// TestParseMCPFileDuplicateID 覆盖同文件内 id 重复只保留第一条。
func TestParseMCPFileDuplicateID(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "mcp.json")
	writeFile(t, path, `{"version":1,"servers":[
		{"id":"dup","transport":"stdio","command":"first"},
		{"id":"DUP","transport":"stdio","command":"second"}
	]}`)

	servers, issues, err := ParseMCPFile(path)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(servers) != 1 {
		t.Fatalf("重复 id 应只保留 1 条,实际 %d: %+v", len(servers), servers)
	}
	if servers[0].Command != "first" {
		t.Fatalf("应保留第一条,实际 %q", servers[0].Command)
	}
	if !hasCode(issues, CodeMCPDuplicateID) {
		t.Fatalf("应报 %s,实际: %+v", CodeMCPDuplicateID, issues)
	}
}

// makeSkill 在给定目录下写一个合法 SKILL.md。
func makeSkill(t *testing.T, dir, name string) string {
	t.Helper()
	content := "---\nname: " + name + "\ndescription: 用于测试的 skill\n---\n" + strings.Repeat("正文内容。", 10) + "\n"
	path := filepath.Join(dir, "SKILL.md")
	writeFile(t, path, content)
	return path
}

// TestScanSkillRootNested 覆盖验收③"嵌套多级":多层子目录都能找到。
func TestScanSkillRootNested(t *testing.T) {
	root := t.TempDir()
	makeSkill(t, filepath.Join(root, "a", "b", "c"), "deep-skill")
	makeSkill(t, filepath.Join(root, "x"), "flat-skill")
	writeFile(t, filepath.Join(root, "y", "notes.skill.md"),
		"---\nname: y-notes\ndescription: 备用形态\n---\n"+strings.Repeat("正文内容。", 10)+"\n")

	skills, err := ScanSkillRoot(root, 6)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if len(skills) != 3 {
		t.Fatalf("应找到 3 个 skill(SKILL.md 两个 + *.skill.md 一个),实际 %d: %v", len(skills), pathsOf(skills))
	}

	ids := map[string]bool{}
	for _, s := range skills {
		ids[s.ID] = true
		if !filepath.IsAbs(s.Path) {
			t.Fatalf("Path 必须绝对化,实际 %q", s.Path)
		}
		if filepath.Clean(s.Path) != s.Path {
			t.Fatalf("Path 必须 Clean,实际 %q", s.Path)
		}
		if s.Root != filepath.Clean(root) {
			t.Fatalf("Root 应为 %q,实际 %q", filepath.Clean(root), s.Root)
		}
	}
	for _, want := range []string{"c", "x", "y"} {
		if !ids[want] {
			t.Fatalf("缺少 id %q,实际: %v", want, ids)
		}
	}
}

// TestScanSkillRootStopsAtMaxDepth 覆盖验收③"超过 maxDepth 停止"。
func TestScanSkillRootStopsAtMaxDepth(t *testing.T) {
	root := t.TempDir()
	// root/d1/d2/d3:depth 3。maxDepth=1 时不该被扫到。
	makeSkill(t, filepath.Join(root, "d1", "d2", "d3"), "too-deep")
	makeSkill(t, filepath.Join(root, "d1"), "shallow")

	skills, err := ScanSkillRoot(root, 1)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("maxDepth=1 时只应找到浅层的 1 个,实际 %d: %v", len(skills), pathsOf(skills))
	}
	if skills[0].ID != "d1" {
		t.Fatalf("应只保留 d1,实际 %q", skills[0].ID)
	}

	// 放开深度后应能找到深的那个。
	skills, err = ScanSkillRoot(root, 6)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if len(skills) != 2 {
		t.Fatalf("maxDepth=6 时应找到 2 个,实际 %d: %v", len(skills), pathsOf(skills))
	}
}

// TestScanSkillRootSkipsGitAndNodeModules 覆盖验收③"跳过 .git 与 node_modules"。
func TestScanSkillRootSkipsGitAndNodeModules(t *testing.T) {
	root := t.TempDir()
	makeSkill(t, filepath.Join(root, "real"), "real-skill")
	// 这些都应被跳过。
	makeSkill(t, filepath.Join(root, ".git", "hooks"), "git-skill")
	makeSkill(t, filepath.Join(root, "node_modules", "pkg"), "nm-skill")
	makeSkill(t, filepath.Join(root, "bin"), "bin-skill")

	skills, err := ScanSkillRoot(root, 6)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("只应找到 real 一个,实际 %d: %v", len(skills), pathsOf(skills))
	}
	if skills[0].ID != "real" {
		t.Fatalf("id = %q, 期望 real", skills[0].ID)
	}
	for _, s := range skills {
		for _, skipped := range []string{".git", "node_modules", "bin"} {
			if strings.Contains(s.Path, skipped) {
				t.Fatalf("不该扫到被跳过的目录 %q: %s", skipped, s.Path)
			}
		}
	}
}

// TestScanSkillRootIssuesAndID 覆盖扫描出来的 skill 带校验 issue,id 来自目录名。
func TestScanSkillRootIssuesAndID(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "No-Name-Here")
	writeFile(t, filepath.Join(dir, "SKILL.md"), "---\ndescription: 缺 name 的 skill\n---\n"+strings.Repeat("正文内容。", 10)+"\n")

	skills, err := ScanSkillRoot(root, 6)
	if err != nil {
		t.Fatalf("扫描失败: %v", err)
	}
	if len(skills) != 1 {
		t.Fatalf("应找到 1 个,实际 %d", len(skills))
	}
	if skills[0].ID != "no-name-here" {
		t.Fatalf("id 应为归一化目录名 no-name-here,实际 %q", skills[0].ID)
	}
	// 缺 name 必须被标记出来。
	found := false
	for _, it := range skills[0].Issues {
		if it.Code == "skill.name_missing" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应把缺 name 记为 skill.name_missing,实际: %+v", skills[0].Issues)
	}
}

// TestScanSkillRootNotDir 覆盖 root 不是目录时报错。
func TestScanSkillRootNotDir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	writeFile(t, path, "x")

	_, err := ScanSkillRoot(path, 6)
	if err == nil {
		t.Fatal("root 是文件时应返回错误")
	}
	if !strings.Contains(err.Error(), "不是目录") {
		t.Fatalf("错误应说明不是目录,实际: %v", err)
	}
}

// TestScanSkillRootMissingRoot 覆盖 root 不存在时的可自纠错误。
func TestScanSkillRootMissingRoot(t *testing.T) {
	_, err := ScanSkillRoot(filepath.Join(t.TempDir(), "missing"), 6)
	if err == nil {
		t.Fatal("root 不存在时应返回错误")
	}
}

func pathsOf(skills []model.Skill) []string {
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		out = append(out, filepath.ToSlash(s.Path))
	}
	return out
}

// TestRunCollectsProblems 覆盖全量扫描的"不许静默失败"：好的路径照常产出，
// 坏的、缺的、有条目被跳过的路径都要带着原因进 Problems，且顺序跟随配置。
func TestRunCollectsProblems(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.json")
	writeFile(t, good, `{"version":1,"servers":[{"id":"ok","transport":"stdio","command":"c"}]}`)
	broken := filepath.Join(dir, "broken.json")
	writeFile(t, broken, `{"servers": [ {"id":`)
	dropped := filepath.Join(dir, "dropped.json")
	writeFile(t, dropped, `{"servers":[{"id":"fine","transport":"stdio","command":"c"},{"id":"bad","transport":"carrier-pigeon"}]}`)
	missing := filepath.Join(dir, "missing.json")
	skillRoot := filepath.Join(dir, "skills")
	makeSkill(t, filepath.Join(skillRoot, "pdf"), "pdf")
	notDir := filepath.Join(dir, "not-a-dir")
	writeFile(t, notDir, "x")

	cfg := config.Config{
		MCPFiles:     []string{good, broken, dropped, missing},
		SkillRoots:   []string{skillRoot},
		SearchRoots:  []string{filepath.Join(dir, "no-such-root"), notDir},
		MaxScanDepth: 6,
	}

	res := Run(cfg)
	if len(res.Servers) != 2 {
		t.Fatalf("应扫出 2 个 server（ok / fine），实际 %d: %+v", len(res.Servers), res.Servers)
	}
	if len(res.Skills) != 1 || res.Skills[0].ID != "pdf" {
		t.Fatalf("应扫到 1 个 SKILL，实际 %+v", res.Skills)
	}

	// MCPFiles: good(无问题) / broken(路径级) / dropped(条目级) / missing(不存在)
	// 根目录: skillRoot(正常) / no-such-root(不存在) / not-a-dir(不是目录)
	// Problem 带切片不能直接比较，先压成只含可比较字段的精简结构。
	type brief struct {
		path, kind string
		missing    bool
	}
	briefOf := func(p Problem) brief {
		return brief{path: filepath.Base(p.Path), kind: p.Kind, missing: p.Missing}
	}
	var got []brief
	for _, p := range res.Problems {
		got = append(got, briefOf(p))
	}
	want := []brief{
		{path: "broken.json", kind: KindMCP},
		{path: "dropped.json", kind: KindMCP},
		{path: "missing.json", kind: KindMCP, missing: true},
		{path: "no-such-root", kind: KindSkill, missing: true},
		{path: "not-a-dir", kind: KindSkill},
	}
	if len(got) != len(want) {
		t.Fatalf("问题清单不对:\n got %+v\nwant %+v\n详情 %+v", got, want, res.Problems)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 个问题不对: got %+v, want %+v", i+1, got[i], want[i])
		}
	}
	if res.Problems[0].Message == "" || res.Problems[4].Message == "" {
		t.Fatalf("坏 JSON 与非目录都该带原因: %+v", res.Problems)
	}
	if issues := res.Problems[1].Issues; len(issues) != 1 || issues[0].Code != CodeMCPBadTransport {
		t.Fatalf("被跳过的条目应作为 issue 报出来，实际 %+v", issues)
	}
}

// TestRunEmptyConfig 空配置扫出空结果，不产生任何问题。
func TestRunEmptyConfig(t *testing.T) {
	if res := Run(config.Config{}); len(res.Servers)+len(res.Skills)+len(res.Problems) != 0 {
		t.Fatalf("空配置应得到空结果，实际 %+v", res)
	}
}
