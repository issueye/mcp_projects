package mcp

// 本文件覆盖 bb_status 的"扫描问题 / 网关端口"两项，以及库来源 skill 在
// 搜索与分页读里的行为（正文改为按 Path 直读后，这条路径必须有断言守着）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/model"
	"blackbear/internal/scan"
)

// TestBBStatusReportsScanProblems bb_status 要把"配置里有、实际没用上"的路径亮出来：
// 列表工具不报这些，不在这里说的话模型会以为机器上就是没有那些条目。
func TestBBStatusReportsScanProblems(t *testing.T) {
	d := newTestDeps(t)
	d.Cfg.GatewayPort = 8791
	d.ScanProblems = []scan.Problem{
		{Path: `D:\cfg\gone.json`, Kind: scan.KindMCP, Missing: true},
		{Path: `D:\cfg\broken.json`, Kind: scan.KindMCP, Message: "scan: 解析 D:\\cfg\\broken.json 失败"},
		{Path: `D:\cfg\dropped.json`, Kind: scan.KindMCP, Issues: []model.Issue{{
			Level: model.LevelError, Code: scan.CodeMCPMissingID, Message: "dropped.json 第 1 条 server 缺少 id",
		}}},
	}
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_status", nil)
	if res.IsError {
		t.Fatalf("bb_status 失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out statusOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content 解析失败: %v (%s)", err, raw)
	}

	if out.Config.GatewayPort != 8791 {
		t.Fatalf("配置摘要应带 gatewayPort，实际 %d", out.Config.GatewayPort)
	}
	// 结构化里给全（含 missing=true 的），由调用方自己分辨。
	if len(out.ScanProblems) != 3 {
		t.Fatalf("scanProblems 应有 3 条，实际 %d: %+v", len(out.ScanProblems), out.ScanProblems)
	}

	// 文字里只强调真正出问题的两处；不存在的缺省候选不算"扫描出了问题"。
	text := contentText(t, res)
	for _, want := range []string{"扫描时有 2 处配置没能用上", `D:\cfg\broken.json`, `D:\cfg\dropped.json`, scan.CodeMCPMissingID} {
		if !strings.Contains(text, want) {
			t.Errorf("bb_status 文本应包含 %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "gone.json") {
		t.Errorf("路径不存在不该被算成扫描问题:\n%s", text)
	}
}

// TestBBStatusCleanWithoutProblems 没有问题时 scanProblems 是空数组而不是 null
// （输出 schema 要求数组），文字里也不出现告警。
func TestBBStatusCleanWithoutProblems(t *testing.T) {
	d := newTestDeps(t)
	sess := newTestSession(t, d)

	res := callTool(t, sess, "bb_status", nil)
	if res.IsError {
		t.Fatalf("bb_status 失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out statusOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content 解析失败: %v (%s)", err, raw)
	}
	if out.ScanProblems == nil || len(out.ScanProblems) != 0 {
		t.Fatalf("scanProblems 应为空数组，实际 %#v", out.ScanProblems)
	}
	if text := contentText(t, res); strings.Contains(text, "扫描时有") {
		t.Fatalf("没有问题时不该出现告警:\n%s", text)
	}
}

// TestBBSkillToolsCoverLibrarySourcedSkills 库来源的 skill 不在 deps.Skills 里，
// 只存在于 library.json 与库内文件。正文改为按 Path 直读后，搜索与分页读都要照常命中。
func TestBBSkillToolsCoverLibrarySourcedSkills(t *testing.T) {
	d := newTestDeps(t)

	src := filepath.Join(t.TempDir(), "archive-tool")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatalf("建目录: %v", err)
	}
	body := "---\nname: archive-tool\ndescription: 归档旧的构建产物\n---\n" +
		"唯一口令 kwartzobble。" + strings.Repeat("正文内容。", 20) + "\n"
	if err := os.WriteFile(filepath.Join(src, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatalf("写 SKILL.md: %v", err)
	}
	if _, err := d.Store.ImportSkillsFromDir(src); err != nil {
		t.Fatalf("ImportSkillsFromDir: %v", err)
	}

	sess := newTestSession(t, d)

	// 关键词只出现在正文里。
	res := callTool(t, sess, "bb_skill_search", map[string]any{"query": "kwartzobble"})
	if res.IsError || !strings.Contains(contentText(t, res), "archive-tool") {
		t.Fatalf("搜正文应命中库来源的 archive-tool: %s", contentText(t, res))
	}

	// 分页读：元信息来自库，正文来自库内副本。
	res = callTool(t, sess, "bb_skill_read", map[string]any{"id": "archive-tool", "offset": 0, "limit": 10})
	if res.IsError {
		t.Fatalf("bb_skill_read 失败: %s", contentText(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out skillReadOut
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("structured content 解析失败: %v (%s)", err, raw)
	}
	if out.Name != "archive-tool" || !strings.Contains(out.Body, "kwartzobble") {
		t.Fatalf("读到的库来源 skill 不对: name=%q body=%q", out.Name, out.Body)
	}

	// 找不到的 id 仍然是 not_found，而不是返回一份空正文。
	res = callTool(t, sess, "bb_skill_read", map[string]any{"id": "no-such-skill"})
	if !res.IsError || !strings.Contains(contentText(t, res), "not_found") {
		t.Fatalf("不存在的 id 应报 not_found: %s", contentText(t, res))
	}
}
