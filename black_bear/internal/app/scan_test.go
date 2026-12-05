package app

// 本文件覆盖"扫描问题不许静默"在界面上的落点，以及几处状态小逻辑：
// 扫描摘要、设置页的扫描问题卡片、配置组状态标签、保存后回写草稿、表单指针。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blackbear/internal/config"
	"blackbear/internal/gateway"
	"blackbear/internal/model"
	"blackbear/internal/scan"

	"github.com/egoist/mygo/ui"
)

func TestSummarizeScanProblems(t *testing.T) {
	one := []model.MCPServer{{ID: "x"}}
	broken := scan.Problem{Path: `D:\cfg\broken.json`, Kind: scan.KindMCP, Message: "scan: 解析失败"}
	dropped := scan.Problem{Path: `D:\cfg\dropped.json`, Kind: scan.KindMCP, Issues: []model.Issue{{
		Level: model.LevelError, Code: scan.CodeMCPMissingID, Message: "第 1 条 server 缺少 id",
	}}}
	third := scan.Problem{Path: `D:\cfg\third.json`, Kind: scan.KindSkill, Message: "不是目录"}
	missing := scan.Problem{Path: `D:\cfg\missing.json`, Kind: scan.KindMCP, Missing: true}

	cases := []struct {
		name          string
		res           scan.Result
		want, notWant []string
		wantEmpty     bool
	}{
		{name: "没有问题", res: scan.Result{Servers: one}, wantEmpty: true},
		{
			name:      "只有不存在的路径且有结果:不算问题",
			res:       scan.Result{Servers: one, Problems: []scan.Problem{missing}},
			wantEmpty: true, notWant: []string{"没有扫描到", "missing.json"},
		},
		{
			name: "什么都没扫到且路径不存在:解释原因",
			res:  scan.Result{Problems: []scan.Problem{missing}},
			want: []string{"没有扫描到任何条目", "1 个配置路径不存在", `D:\cfg\missing.json`},
		},
		{
			name: "路径级问题(坏 JSON)",
			res:  scan.Result{Servers: one, Problems: []scan.Problem{broken}},
			want: []string{"扫描时有 1 处配置没能用上", "broken.json", "解析失败"},
		},
		{
			name: "条目被跳过",
			res:  scan.Result{Servers: one, Problems: []scan.Problem{dropped}},
			want: []string{"扫描时有 1 处配置没能用上", "dropped.json", "第 1 条 server 缺少 id"},
		},
		{
			name:    "超过两处只摘要两条",
			res:     scan.Result{Servers: one, Problems: []scan.Problem{broken, dropped, third}},
			want:    []string{"扫描时有 3 处配置没能用上", "另有 1 处,详见设置页"},
			notWant: []string{"third.json", "不是目录"},
		},
	}
	for _, c := range cases {
		got := summarizeScanProblems(c.res)
		if c.wantEmpty {
			if got != "" {
				t.Errorf("%s: 应为空,实际 %q", c.name, got)
			}
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("%s: 摘要应包含 %q,实际 %q", c.name, want, got)
			}
		}
		for _, bad := range c.notWant {
			if strings.Contains(got, bad) {
				t.Errorf("%s: 摘要不该包含 %q,实际 %q", c.name, bad, got)
			}
		}
	}
}

// TestStartupScanProblemsAreSurfaced 启动那次扫描是 main 做的;它出过的问题要带进界面,
// 首屏就说出来,不能等用户点刷新。
func TestStartupScanProblemsAreSurfaced(t *testing.T) {
	base := newEmptyApp(t)
	deps := base.deps
	deps.ScanProblems = []scan.Problem{{Path: `D:\cfg\broken.json`, Kind: scan.KindMCP, Message: "scan: 解析失败"}}

	a := New(deps)
	if !strings.Contains(a.lastErr, "broken.json") || !strings.Contains(a.lastErr, "扫描时有 1 处") {
		t.Fatalf("启动时的扫描问题应进状态条,实际 lastErr=%q", a.lastErr)
	}
}

// TestSettingsPageListsScanProblems 设置页逐条列出扫描问题;没有问题时整张卡片不出现。
func TestSettingsPageListsScanProblems(t *testing.T) {
	a := newTestApp(t)
	a.activePage = pageSettings
	a.scanProblems = []scan.Problem{
		{Path: `D:\cfg\gone.json`, Kind: scan.KindMCP, Missing: true},
		{Path: `D:\cfg\broken.json`, Kind: scan.KindMCP, Message: "scan: 解析失败(需是合法 JSON)"},
	}

	tt := ui.NewTester(a.view, 1280, 800)
	tt.Frame()
	for _, want := range []string{"扫描问题 · 1 处", `D:\cfg\broken.json`} {
		if !tt.HasText(want) {
			t.Fatalf("设置页应有 %q;实际:%v", want, tt.Texts())
		}
	}
	// 路径不存在的不算扫描问题(它们由 mcpFiles 卡片里的"未找到"提示负责)。
	if tt.HasText(`D:\cfg\gone.json`) {
		t.Fatalf("不存在的路径不该出现在扫描问题里;实际:%v", tt.Texts())
	}

	a.scanProblems = nil
	tt.Frame()
	if tt.HasText("扫描问题") {
		t.Fatalf("没有问题时不该出现扫描问题卡片;实际:%v", tt.Texts())
	}
}

func TestGroupStateLabel(t *testing.T) {
	cases := []struct {
		st     gateway.Status
		label  string
		danger bool
	}{
		{gateway.Status{}, "未运行", false},
		{gateway.Status{Running: true, Tools: 3}, "运行中", false},
		{gateway.Status{Running: true}, "运行中 · 0 工具", true},
		{gateway.Status{Running: true, ErrText: "全部 2 个成员都未连上"}, "成员全失败", true},
		{gateway.Status{Running: true, Tools: 2, ErrText: "1/3 个成员未连上"}, "部分成员失败", true},
	}
	for _, c := range cases {
		label, danger := groupStateLabel(c.st)
		if label != c.label || danger != c.danger {
			t.Errorf("groupStateLabel(%+v) = %q/%v, 期望 %q/%v", c.st, label, danger, c.label, c.danger)
		}
	}
}

// TestSaveSettingsResyncsDraftNumbers 把探测超时填成 0 会被 Normalize 拉回缺省值。
// 不回写输入框的话,框里还是 0、页头也没有"未保存",看着像"存进去了 0"。
func TestSaveSettingsResyncsDraftNumbers(t *testing.T) {
	a := newTestApp(t)
	a.ensureDraft()
	a.draftProbe = 0
	a.draftPort = 99999

	a.saveSettings()

	if a.cfg.ProbeTimeoutSec != config.DefaultProbeTimeoutSec || a.cfg.GatewayPort != config.DefaultGatewayPort {
		t.Fatalf("越界值应回落缺省,实际 探测=%d 端口=%d", a.cfg.ProbeTimeoutSec, a.cfg.GatewayPort)
	}
	if float64(a.cfg.ProbeTimeoutSec) != a.draftProbe || float64(a.cfg.GatewayPort) != a.draftPort {
		t.Fatalf("输入框应回写成生效值,实际 探测=%v 端口=%v", a.draftProbe, a.draftPort)
	}
	if a.draftDirty() {
		t.Fatal("刚保存完不该还显示未保存")
	}
}

// TestParseAddFormDoesNotAliasAppState 写进模型的 Enabled 指针不能指向界面状态:
// 条目随后会被写盘,用户再改勾选框不该反过来改它。
func TestParseAddFormDoesNotAliasAppState(t *testing.T) {
	a := newTestApp(t)
	a.addID = "night-mem"
	a.addTransIdx = 0
	a.addCommand = "memmcp"
	a.addEnabled = true

	srv, err := a.parseAddForm()
	if err != nil {
		t.Fatalf("parseAddForm: %v", err)
	}
	a.addEnabled = false // 用户随后又改了勾选框

	if srv.Enabled == nil || !*srv.Enabled {
		t.Fatalf("解析出的条目应保持 enabled=true,实际 %v", srv.Enabled)
	}
}

// TestScanRunProblemsReachSummary scan.Run 跑出来的问题要能原样喂给摘要函数:
// reload 走的就是这条路(问题在 goroutine 里产出,回主循环后交给 summarize)。
func TestScanRunProblemsReachSummary(t *testing.T) {
	dir := t.TempDir()
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte(`{"servers": [ {"id":`), 0o644); err != nil {
		t.Fatalf("写文件: %v", err)
	}

	res := scan.Run(config.Config{MCPFiles: []string{broken}})
	if len(res.Problems) != 1 || res.Problems[0].Message == "" {
		t.Fatalf("坏 JSON 应作为路径级问题报出,实际 %+v", res.Problems)
	}
	if got := summarizeScanProblems(res); !strings.Contains(got, "broken.json") {
		t.Fatalf("摘要应点出问题文件,实际 %q", got)
	}
}
