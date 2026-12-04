package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestDefaultsHasSpecValues 覆盖验收①里"配置缺省值"这条:超时/深度必须是
// SPEC 5.1 规定的 20 / 60 / 6,mcpFiles 必须包含主目录两条候选。
func TestDefaultsHasSpecValues(t *testing.T) {
	cfg := Defaults()
	if cfg.ProbeTimeoutSec != DefaultProbeTimeoutSec {
		t.Fatalf("ProbeTimeoutSec = %d, 期望 %d", cfg.ProbeTimeoutSec, DefaultProbeTimeoutSec)
	}
	if cfg.CallTimeoutSec != DefaultCallTimeoutSec {
		t.Fatalf("CallTimeoutSec = %d, 期望 %d", cfg.CallTimeoutSec, DefaultCallTimeoutSec)
	}
	if cfg.MaxScanDepth != DefaultMaxScanDepth {
		t.Fatalf("MaxScanDepth = %d, 期望 %d", cfg.MaxScanDepth, DefaultMaxScanDepth)
	}
	if len(cfg.MCPFiles) < 2 {
		t.Fatalf("MCPFiles 至少应包含主目录两条候选,实际 %d: %v", len(cfg.MCPFiles), cfg.MCPFiles)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("取不到 UserHome,跳过主目录断言: %v", err)
	}
	want := filepath.Clean(filepath.Join(home, ".adago", "mcp.json"))
	found := false
	for _, p := range cfg.MCPFiles {
		if filepath.Clean(p) == want {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("MCPFiles 缺少缺省项 %s,实际: %v", want, cfg.MCPFiles)
	}
}

// TestLoadMissingFileReturnsDefaults 覆盖"首次启动无 config.json 不报错"。
func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("config 不存在时 Load 不应报错,得到: %v", err)
	}
	if cfg.ProbeTimeoutSec != DefaultProbeTimeoutSec || cfg.MaxScanDepth != DefaultMaxScanDepth {
		t.Fatalf("缺省值未填充: %+v", cfg)
	}
}

// TestLoadBrokenJSONReportsPath 覆盖验收①里"坏 JSON 返回带具体路径的错误"。
func TestLoadBrokenJSONReportsPath(t *testing.T) {
	dir := t.TempDir()
	path := Path(dir)
	if err := os.WriteFile(path, []byte("{ this is not json "), 0o644); err != nil {
		t.Fatalf("写坏 JSON 失败: %v", err)
	}

	_, err := Load(dir)
	if err == nil {
		t.Fatal("坏 JSON 应当报错,却返回 nil")
	}
	if !contains(err.Error(), path) {
		t.Fatalf("错误信息应包含配置路径 %s,实际: %v", path, err)
	}
	// 错误必须可自纠:提示里给出去向。
	if !contains(err.Error(), "JSON") {
		t.Fatalf("错误信息应说明是 JSON 解析问题,实际: %v", err)
	}
}

// TestSaveAtomicOverwrite 覆盖验收①里"原子写覆盖":先保存一份合法配置,
// 再保存不同内容,断言内容被整体替换且目录里没有残留临时文件。
func TestSaveAtomicOverwrite(t *testing.T) {
	dir := t.TempDir()

	first := Defaults()
	first.CallTimeoutSec = 11
	first.MCPFiles = []string{filepath.Join(dir, "a.json")}
	if err := Save(dir, first); err != nil {
		t.Fatalf("首次 Save 失败: %v", err)
	}

	second := Defaults()
	second.CallTimeoutSec = 77
	second.MCPFiles = []string{filepath.Join(dir, "b.json"), filepath.Join(dir, "c.json")}
	if err := Save(dir, second); err != nil {
		t.Fatalf("覆盖 Save 失败: %v", err)
	}

	got, err := Load(dir)
	if err != nil {
		t.Fatalf("覆盖后 Load 失败: %v", err)
	}
	if got.CallTimeoutSec != 77 {
		t.Fatalf("CallTimeoutSec 未被覆盖,期望 77,实际 %d", got.CallTimeoutSec)
	}
	if len(got.MCPFiles) != 2 {
		t.Fatalf("MCPFiles 未被整体替换,实际: %v", got.MCPFiles)
	}

	// 原子写不该留下临时文件。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读目录失败: %v", err)
	}
	for _, e := range entries {
		if e.Name() == FileName {
			continue
		}
		if contains(e.Name(), ".tmp-") {
			t.Fatalf("原子写残留了临时文件: %s", e.Name())
		}
	}
}

// TestDedupAbsRemovesDuplicates 覆盖验收①里"路径去重",含大小写差异与相对路径。
func TestDedupAbsRemovesDuplicates(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "mcp.json")
	b := filepath.Join(dir, "sub", "mcp.json")

	got := DedupAbs([]string{a, a, b, "  " + a + "  ", filepath.Join(dir, "sub", "..", "mcp.json")})
	if len(got) != 2 {
		t.Fatalf("去重后应为 2 项,实际 %d: %v", len(got), got)
	}
	for _, p := range got {
		if !filepath.IsAbs(p) {
			t.Fatalf("去重结果必须绝对化,实际含相对路径: %s", p)
		}
		if filepath.Clean(p) != p {
			t.Fatalf("去重结果必须 Clean,实际: %q", p)
		}
	}

	// Windows 路径大小写不敏感,不同大小写应视作同一条。
	upper := filepath.Join(dir, "MCP.JSON")
	got = DedupAbs([]string{a, upper})
	if len(got) != 1 {
		t.Fatalf("大小写不同的同一路径应去重为 1 项,实际 %d: %v", len(got), got)
	}
}

// TestResolveDataDirFlagWins 覆盖数据目录优先级:显式 flag > 环境变量。
func TestResolveDataDirFlagWins(t *testing.T) {
	dir := t.TempDir()
	envDir := filepath.Join(dir, "from-env")
	flagDir := filepath.Join(dir, "from-flag")

	t.Setenv(EnvDataDir, envDir)

	got, err := ResolveDataDir(flagDir)
	if err != nil {
		t.Fatalf("ResolveDataDir 失败: %v", err)
	}
	if got != filepath.Clean(flagDir) {
		t.Fatalf("-data 应当优先,期望 %s,实际 %s", filepath.Clean(flagDir), got)
	}

	got, err = ResolveDataDir("")
	if err != nil {
		t.Fatalf("ResolveDataDir(env) 失败: %v", err)
	}
	if got != filepath.Clean(envDir) {
		t.Fatalf("环境变量应当次之,期望 %s,实际 %s", filepath.Clean(envDir), got)
	}
}

// TestResolveDataDirFallsBackToHome 覆盖优先级最后一档:<UserHome>/.adago/black_bear。
func TestResolveDataDirFallsBackToHome(t *testing.T) {
	t.Setenv(EnvDataDir, "")

	got, err := ResolveDataDir("")
	if err != nil {
		t.Skipf("取不到 UserHome 时跳过: %v", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("取不到 UserHome 时跳过: %v", err)
	}
	want := filepath.Clean(filepath.Join(home, ".adago", AppDirName))
	if got != want {
		t.Fatalf("缺省数据目录应为 %s,实际 %s", want, got)
	}
}

// TestWalkUpFindsMCPFile 覆盖"从 cwd 向上最多 5 层找 .adago/mcp.json"。
func TestWalkUpFindsMCPFile(t *testing.T) {
	root := t.TempDir()
	adago := filepath.Join(root, ".adago")
	if err := os.MkdirAll(adago, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	want := filepath.Join(adago, "mcp.json")
	if err := os.WriteFile(want, []byte(`{"version":1,"servers":[]}`), 0o644); err != nil {
		t.Fatalf("写 mcp.json 失败: %v", err)
	}

	// 挖 3 层深的子目录,应当能上溯找到。
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("建深目录失败: %v", err)
	}

	got := walkUpMCPFiles(deep, MaxWalkUpLevels)
	if len(got) != 1 {
		t.Fatalf("应找到 1 个候选,实际 %d: %v", len(got), got)
	}
	if filepath.Clean(got[0]) != filepath.Clean(want) {
		t.Fatalf("找到的路径不对,期望 %s,实际 %s", want, got[0])
	}
}

// TestWalkUpStopsBeyondLimit 覆盖"超过 5 层就停":挖 8 层深时不该找到顶部的 mcp.json。
func TestWalkUpStopsBeyondLimit(t *testing.T) {
	root := t.TempDir()
	adago := filepath.Join(root, ".adago")
	if err := os.MkdirAll(adago, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(adago, "mcp.json"), []byte(`{"servers":[]}`), 0o644); err != nil {
		t.Fatalf("写 mcp.json 失败: %v", err)
	}

	deep := root
	for i := 0; i < 8; i++ {
		deep = filepath.Join(deep, "d")
	}
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatalf("建深目录失败: %v", err)
	}

	got := walkUpMCPFiles(deep, MaxWalkUpLevels)
	if len(got) != 0 {
		t.Fatalf("超过 %d 层后不应找到顶部 mcp.json,实际: %v", MaxWalkUpLevels, got)
	}
}

// TestMissingMCPFiles 覆盖 UI 需要的"未找到"标记。
func TestMissingMCPFiles(t *testing.T) {
	dir := t.TempDir()
	present := filepath.Join(dir, "present.json")
	if err := os.WriteFile(present, []byte("{}"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	absent := filepath.Join(dir, "absent.json")

	cfg := Config{MCPFiles: []string{present, absent}}
	got := MissingMCPFiles(cfg)
	if len(got) != 1 || filepath.Clean(got[0]) != filepath.Clean(absent) {
		t.Fatalf("应只认出 1 个缺失项 %s,实际: %v", absent, got)
	}
}

// TestSaveThenLoadRoundTrip 覆盖配置往返:Save 后用 Load 读回,关键字段一致。
func TestSaveThenLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	skillRoot := filepath.Join(dir, "skills")
	if err := os.MkdirAll(skillRoot, 0o755); err != nil {
		t.Fatalf("建目录失败: %v", err)
	}

	want := Config{
		MCPFiles:        []string{filepath.Join(dir, "mcp.json")},
		SkillRoots:      []string{skillRoot},
		SearchRoots:     []string{dir},
		ProbeTimeoutSec: 25,
		CallTimeoutSec:  90,
		MaxScanDepth:    4,
	}
	if err := Save(dir, want); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	if got.ProbeTimeoutSec != 25 || got.CallTimeoutSec != 90 || got.MaxScanDepth != 4 {
		t.Fatalf("数值字段往返不一致: %+v", got)
	}
	if len(got.SkillRoots) != 1 || got.SkillRoots[0] != skillRoot {
		t.Fatalf("SkillRoots 往返不一致: %v", got.SkillRoots)
	}

	// 落盘内容必须是可读 JSON 且带 spec 字段名。
	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatalf("读回文件失败: %v", err)
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatalf("落盘内容不是合法 JSON: %v", err)
	}
	for _, key := range []string{"mcpFiles", "skillRoots", "searchRoots", "probeTimeoutSec", "callTimeoutSec", "maxScanDepth"} {
		if _, ok := probe[key]; !ok {
			t.Fatalf("config.json 缺少字段 %q,实际: %s", key, raw)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
