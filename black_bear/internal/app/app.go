// Package app 用 MyGo + Lobe MyGo 画 black_bear 的桌面管理台。
//
// 画法与 browser_use 的 internal/app 一致:每帧先 theme.Apply(c),颜色与控件
// 一律取自 theme.TokensOf(c) 与 lobe-mygo 组件,不自绘色板。
//
// 架构要点:MyGo 的 View 每帧被调用,状态放在 App 字段里。任何会阻塞的操作
// (探测 MCP、调用工具)都必须放到 goroutine,结果经 mygo.RunOnMain 回主循环 ——
// 否则窗口会卡死。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"blackbear/internal/config"
	"blackbear/internal/gateway"
	"blackbear/internal/mcp"
	"blackbear/internal/model"
	"blackbear/internal/probe"
	"blackbear/internal/scan"
	"blackbear/internal/skillmd"
	"blackbear/internal/store"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// 页面标识。切页只改 activePage,不重建数据。
const (
	pageMCP      = "mcp"
	pageSkill    = "skill"
	pageLibrary  = "library"
	pageGroups   = "groups"
	pageSettings = "settings"
)

// 窗口尺寸(SPEC 第 6 节)。
const (
	winWidth       = 1280
	winHeight      = 800
	statusBarH     = 24
	navDefaultW    = 280
	detailDefaultW = 420
)

// App 是管理台的运行时状态。
//
// servers / skills 是"当前展示的快照":启动时从 mcp.Deps 的 Scanned/Skills 拷一份,
// 点刷新时按配置重新扫描。不直接改 Deps 里的切片,避免与 MCP server 那边共享可变状态。
//
// 线程约定:除 *_test.go,所有字段只在 UI 线程读写;goroutine 的结果一律经
// mygo.RunOnMain 回到主循环再落状态(见 runAsync)。因此这里不需要锁。
type App struct {
	deps    mcp.Deps
	cfg     config.Config
	dataDir string

	servers []model.MCPServer
	skills  []model.Skill
	// scanProblems 是最近一次扫描出的问题(坏掉的 mcp.json、被跳过的条目……)。
	// 设置页逐条列出,状态条给一句摘要;不存下来的话列表缺了条目也没人知道为什么。
	scanProblems []scan.Problem

	// UI 状态
	activePage  string
	selectedMCP string
	selectedSk  string
	query       string
	skillFilter int // 0 全部 / 1 仅有 issue;SKILL 页的筛选段选控件
	navWidth    float32
	navExpanded bool
	detailWidth float32
	detailOpen  bool

	// SKILL 文件浏览弹层：左侧技能目录，右侧选中文件内容。
	// 目录只在打开时扫一次，文件内容只在切换文件时读，避免每帧读盘。
	skillViewOpen      bool
	skillViewTitle     string
	skillViewDir       string
	skillViewFiles     []skillFileEntry
	skillViewExpanded  map[string]bool
	skillViewSel       string
	skillViewText      string
	skillViewPreview   string
	skillViewErr       string
	skillViewBinary    bool
	skillViewTruncated bool
	skillViewSize      int64
	// skillViewMode 只对 Markdown 有意义：0 视图（渲染），1 源码。
	skillViewMode int

	// 同步状态
	scanning bool
	lastErr  string
	toastErr string

	// busy 非空表示有一个会阻塞的操作在跑(探测/调用/导入/导出),按钮据此禁用。
	busy     string
	lastOpMS int64

	// 提示:成功类消息只弹一次,用序号去重(错误走 lastErr/toastErr)。
	notice    string
	noticeSeq int
	shownSeq  int

	// 联调:探测结果只对 probeID 这个 MCP 有效,切到别的条目自动不显示。
	probeID  string
	probeRes probe.ProbeResult
	probeErr string

	// schemaOpen 记住每个工具 inputSchema 折叠块的开关(键 = mcp id + 工具名)。
	schemaOpen map[string]*bool

	// 调用工具弹窗与结果。callServer 标记结果属于哪个 MCP。
	callOpen    bool
	callServer  string
	callTool    string
	callArgs    string
	callFormErr string
	callText    string
	callIsError bool
	callErr     string
	confirmCall bool

	// 库页
	libMCPPath    string
	libSkillDir   string
	libExportPath string
	libExportRoot string
	libExportID   string
	libStats      store.Stats
	libBackups    []store.Backup
	libSkills     []model.Skill

	// 配置组
	groups     []model.Group
	groupSel   string
	gw         *gateway.Manager
	gwStatus   []gateway.Status
	exportPath string

	// 配置组新建弹层
	groupOpen       bool
	groupID         string
	groupName       string
	groupMembers    []string
	groupCandidates []model.MCPServer
	groupFormErr    string

	// 添加 MCP 表单
	addOpen      bool
	addID        string
	addTransIdx  int
	addCommand   string
	addArgs      string
	addURL       string
	addEnv       string
	addEnabled   bool
	addProbe     bool
	addSaveToMCP bool
	addTarget    string
	addFormErr   string
	addConfirm   bool

	// 设置页:编辑中的配置副本;数值用 float64 直接绑 field.InputNumber。
	draft      config.Config
	draftReady bool
	draftProbe float64
	draftCall  float64
	draftDepth float64
	draftPort  float64

	win *mygo.Window

	// 托盘与"隐藏到托盘"状态。tray 为 nil 时窗口关闭仍然退出，避免没有出口。
	tray     *mygo.Tray
	quitting bool
}

// New 构造管理台。deps 里必须带 Cfg / DataDir / Store;Scanned 与 Skills
// 是启动时扫到的快照,这里拷贝一份作为首屏数据。
func New(deps mcp.Deps) *App {
	a := &App{
		deps:        deps,
		dataDir:     deps.DataDir,
		activePage:  pageMCP,
		navWidth:    navDefaultW,
		navExpanded: true,
		detailWidth: detailDefaultW,
		detailOpen:  true,
	}
	if deps.Cfg != nil {
		a.cfg = cloneConfig(*deps.Cfg)
	} else {
		a.cfg = config.Defaults()
	}
	a.cfg.Normalize()
	a.servers = append([]model.MCPServer(nil), deps.Scanned...)
	a.skills = append([]model.Skill(nil), deps.Skills...)
	a.scanProblems = deps.ScanProblems
	// 启动那次扫描是 main 做的;它出过的问题要在首屏就说出来,不能等用户点刷新。
	a.lastErr = summarizeScanProblems(scan.Result{
		Servers: a.servers, Skills: a.skills, Problems: a.scanProblems,
	})
	a.mergeLibrary()
	if deps.Store != nil {
		a.groups, _ = deps.Store.ListGroups()
		if len(a.groups) > 0 {
			a.groupSel = a.groups[0].ID
		}
	}
	a.addEnabled = true
	a.exportPath = filepath.Join(a.dataDir, "group-export.mcp.json")
	a.pickDefaults()
	a.refreshLibrary()
	return a
}

// pickDefaults 让首屏就有一个选中项,避免详情区一上来就是空状态。
func (a *App) pickDefaults() {
	if a.selectedMCP == "" && len(a.servers) > 0 {
		a.selectedMCP = a.servers[0].ID
	}
	if a.selectedSk == "" && len(a.skills) > 0 {
		a.selectedSk = a.skills[0].ID
	}
}

// Run 打开窗口并进入事件循环。窗口尺寸取自 SPEC 第 6 节。
func (a *App) Run() error {
	mygo.App.SetName("black_bear")
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		// 真正退出（系统关机/托盘菜单）时不再拦截窗口关闭。
		a.quitting = true
	})
	mygo.App.WhenReady(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:           "black_bear · MCP & SKILL 管理台",
			Width:           winWidth,
			Height:          winHeight,
			MinWidth:        900,
			MinHeight:       600,
			TitleBarStyle:   mygo.TitleBarHidden,
			TitleBarHeight:  40,
			BackgroundColor: "light-dark(#FAFAFA, #000000)",
			Content:         ui.View(a.view),
		})
		a.win.OnClose(func(e *mygo.CloseEvent) {
			// 有托盘时点 X 只隐藏窗口；退出走托盘菜单。
			if a.quitting || a.tray == nil {
				return
			}
			e.PreventDefault()
			a.win.Hide()
		})
		a.startGateway()
		a.startTray()
	})
	return mygo.App.Run()
}

// startGateway 在 GUI 进程内启动配置组网关（127.0.0.1:{gatewayPort}）。
// 端口被占用时只记一条错误，管理台照常可用。
func (a *App) startGateway() {
	if a.deps.Store == nil {
		return
	}
	a.gw = gateway.New(a.cfg.GatewayPort, a.resolveMember)
	a.gw.SetTimeouts(
		time.Duration(a.cfg.ProbeTimeoutSec)*time.Second,
		time.Duration(a.cfg.CallTimeoutSec)*time.Second,
	)
	go func() {
		err := a.gw.Start()
		mygo.RunOnMain(func() {
			if err != nil {
				a.lastErr = err.Error()
				a.invalidate()
				return
			}
			a.syncGroups()
		})
	}()
}

// resolveMember 把组成员 id 解析成库里的 MCP 配置（网关只认库）。
func (a *App) resolveMember(id string) (model.MCPServer, bool) {
	if a.deps.Store == nil {
		return model.MCPServer{}, false
	}
	servers, err := a.deps.Store.ListMCPServers("")
	if err != nil {
		return model.MCPServer{}, false
	}
	for _, s := range servers {
		if strings.EqualFold(s.ID, id) {
			return s, true
		}
	}
	return model.MCPServer{}, false
}

// syncGroups 在后台按最新组列表收敛端点，回主循环落状态。
func (a *App) syncGroups() {
	if a.gw == nil {
		return
	}
	groups := append([]model.Group(nil), a.groups...)
	go func() {
		st := a.gw.Apply(groups)
		mygo.RunOnMain(func() {
			a.gwStatus = st
			a.invalidate()
		})
	}()
}

// reload 重新扫一遍配置里的 mcpFiles 与 skillRoots,替换首屏快照。
//
// 走 goroutine:扫描可能读很多文件,不能阻塞 View。结果经 RunOnMain 回主循环,
// 再 Invalidate 重绘 —— 这是本项目"异步结果回传"的统一做法。
//
// 扫出的问题(坏 JSON、被跳过的条目)在这里落到 lastErr 与设置页:不声不响地
// 少几项,用户只会以为配置没生效。
func (a *App) reload() {
	if a.scanning {
		return
	}
	a.scanning = true
	cfg := a.cfg
	go func() {
		res := scan.Run(cfg)
		mygo.RunOnMain(func() {
			a.scanning = false
			a.servers, a.skills = res.Servers, res.Skills
			a.scanProblems = res.Problems
			a.mergeLibrary()
			// 选中项可能已不存在,重挑一次。
			a.selectedMCP = keepOrPick(a.selectedMCP, mcpIDs(a.servers))
			a.selectedSk = keepOrPick(a.selectedSk, skillIDs(a.skills))
			a.pickDefaults()
			a.lastErr = summarizeScanProblems(res)
			a.invalidate()
		})
	}()
}

// invalidate 请求重绘;win 还没建好时静默跳过(启动早期会走到这里)。
func (a *App) invalidate() {
	if a.win != nil {
		a.win.Invalidate()
	}
}

// mcpIDs / skillIDs 与 keepOrPick 支撑"选中项失效后重挑"。
func mcpIDs(servers []model.MCPServer) []string {
	out := make([]string, 0, len(servers))
	for _, s := range servers {
		out = append(out, s.ID)
	}
	return out
}

func skillIDs(skills []model.Skill) []string {
	out := make([]string, 0, len(skills))
	for _, s := range skills {
		out = append(out, s.ID)
	}
	return out
}

// keepOrPick 在 ids 里保留 cur(若还在),否则退到第一个;ids 为空时返回 ""。
func keepOrPick(cur string, ids []string) string {
	for _, id := range ids {
		if strings.EqualFold(id, cur) {
			return id
		}
	}
	if len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// filterMCP 按搜索框关键词过滤 MCP 列表(匹配 id / command / url,大小写不敏感)。
func (a *App) filterMCP() []model.MCPServer {
	q := strings.ToLower(strings.TrimSpace(a.query))
	if q == "" {
		return a.servers
	}
	out := make([]model.MCPServer, 0, len(a.servers))
	for _, s := range a.servers {
		hay := strings.ToLower(s.ID + " " + s.Command + " " + s.URL + " " + s.Transport)
		if strings.Contains(hay, q) {
			out = append(out, s)
		}
	}
	return out
}

// filterSkills 按关键词过滤 SKILL(匹配 id / name / description),并叠加页面的
// "仅有 issue" 筛选。两个筛选都生效时结果取交集。
func (a *App) filterSkills() []model.Skill {
	q := strings.ToLower(strings.TrimSpace(a.query))
	out := make([]model.Skill, 0, len(a.skills))
	for _, s := range a.skills {
		if a.skillFilter == 1 {
			if errs, warns := issueCount(s.Issues); errs == 0 && warns == 0 {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(s.ID + " " + s.Name + " " + s.Description)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, s)
	}
	return out
}

// pageHasDetail 报告某页是否使用右侧详情面板。库/设置页没有"选中项"可看,
// 留一块 420 宽的空白只会浪费空间,所以这两页直接铺满主区。
func pageHasDetail(page string) bool {
	return page == pageMCP || page == pageSkill || page == pageGroups
}

// pageHasSelection 报告当前页是否有可展示的选中项。扫描不到任何条目时,
// 详情面板整块收起,让空状态占满整页。
func (a *App) pageHasSelection() bool {
	switch a.activePage {
	case pageMCP:
		_, ok := a.findMCP(a.selectedMCP)
		return ok
	case pageSkill:
		_, ok := a.findSkill(a.selectedSk)
		return ok
	case pageGroups:
		_, ok := a.findGroup(a.groupSel)
		return ok
	}
	return false
}

// findMCP / findSkill 按 id 取当前快照里的条目。
func (a *App) findMCP(id string) (model.MCPServer, bool) {
	for _, s := range a.servers {
		if s.ID == id {
			return s, true
		}
	}
	return model.MCPServer{}, false
}

func (a *App) findSkill(id string) (model.Skill, bool) {
	for _, s := range a.skills {
		if s.ID == id {
			return s, true
		}
	}
	return model.Skill{}, false
}

// endpoint 返回一句 endpoint 描述(stdio 是 command + args,其余是 url)。
func endpoint(s model.MCPServer) string {
	if s.Transport == model.TransportStdio {
		if len(s.Args) == 0 {
			return s.Command
		}
		return s.Command + " " + strings.Join(s.Args, " ")
	}
	return s.URL
}

// enabledLabel 把 *bool 的启用状态转成人话。
func enabledLabel(s model.MCPServer) string {
	if s.Enabled == nil {
		return "未指定"
	}
	if *s.Enabled {
		return "启用"
	}
	return "停用"
}

// issueCount 汇总 error/warn 数量,供列表 Extra 与状态条用。
func issueCount(issues []model.Issue) (errs, warns int) {
	for _, it := range issues {
		switch it.Level {
		case model.LevelError:
			errs++
		case model.LevelWarn:
			warns++
		}
	}
	return errs, warns
}

// clip 截断到 n 个字符(按 rune,避免中文被切坏)。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

// maskEnv 只显示 env 的键名,值统一打码 —— 安全硬要求:值里常有 token。
func maskEnv(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	// 键名排序,避免 map 遍历顺序抖动导致 UI 每帧跳。
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"=***")
	}
	return strings.Join(parts, "  ")
}

// ---- 异步操作 --------------------------------------------------------------

// runAsync 在 goroutine 里跑一次阻塞操作,结束后回主循环落状态。
//
// 约定:work 不碰 App 字段(它跑在别的线程);done 只在主循环里执行。
// 同一时刻只允许一个阻塞操作(busy 非空即拒绝),避免两个操作争同一个库文件。
func runAsync[T any](a *App, label string, work func() (T, error), done func(T, error)) bool {
	if a.busy != "" {
		a.lastErr = "已有操作在进行:" + a.busy
		return false
	}
	a.busy = label
	a.lastErr = ""
	a.invalidate()
	go func() {
		start := time.Now()
		v, err := work()
		ms := time.Since(start).Milliseconds()
		mygo.RunOnMain(func() {
			a.busy = ""
			a.lastOpMS = ms
			done(v, err)
			a.invalidate()
		})
	}()
	return true
}

// succeed 记录一条成功提示(Toast 只弹一次,由 view 的 notify 负责)。
func (a *App) succeed(msg string) {
	a.lastErr = ""
	// 清掉已弹过的错误,让"成功之后又犯了同一个错"能再次被看到。
	a.toastErr = ""
	a.notice = msg
	a.noticeSeq++
}

// fail 记录一条失败(同样由 notify 弹 Toast)。
func (a *App) fail(err error) {
	if err == nil {
		return
	}
	a.lastErr = err.Error()
}

// refreshLibrary 重新读库统计与备份清单。只在主循环里调用(文件很小)。
func (a *App) refreshLibrary() {
	if a.deps.Store == nil {
		return
	}
	if st, err := a.deps.Store.Stats(); err == nil {
		a.libStats = st
	}
	if bs, err := a.deps.Store.Backups(); err == nil {
		a.libBackups = bs
	}
	if sk, err := a.deps.Store.ListSkills(""); err == nil {
		a.libSkills = sk
	}
}

// ---- MCP 联调 --------------------------------------------------------------

// probeFunc 是探测函数的签名(deps.ProbeFn 与 probe.Probe 同形)。
type probeFunc func(ctx context.Context, srv model.MCPServer, timeout time.Duration) (probe.ProbeResult, error)

// probeFn 返回探测实现。与 MCP 工具共用同一个注入点(deps.ProbeFn):
// 单测里换成替身就不必真的起子进程,详情页与「添加 MCP」表单走的也都是它。
// 只在主循环里调用。
func (a *App) probeFn() probeFunc {
	if a.deps.ProbeFn != nil {
		return a.deps.ProbeFn
	}
	return probe.Probe
}

// probeSelected 连接当前选中的 MCP 并列出工具。
func (a *App) probeSelected() {
	s, ok := a.findMCP(a.selectedMCP)
	if !ok {
		a.fail(fmt.Errorf("先选一个 MCP"))
		return
	}
	timeout := time.Duration(a.cfg.ProbeTimeoutSec) * time.Second
	probeFn := a.probeFn()
	runAsync(a, "探测 "+s.ID, func() (probe.ProbeResult, error) {
		return probeFn(context.Background(), s, timeout)
	}, func(res probe.ProbeResult, err error) {
		a.probeID = s.ID
		a.probeRes = res
		if err != nil {
			a.probeErr = err.Error()
			if h := probe.HintOf(err); h != "" {
				a.probeErr += "\n提示: " + h
			}
			a.lastErr = "探测 " + s.ID + " 失败: " + a.probeErr
			return
		}
		a.probeErr = ""
		a.succeed(fmt.Sprintf("%s 连接成功,列出 %d 个工具(%dms)", s.ID, len(res.Tools), res.MS))
	})
}

// ---- 调用工具 --------------------------------------------------------------

// callTools 返回可选的工具名(来自最近一次对同一个 MCP 的探测)。
func (a *App) callTools() []probe.ToolInfo {
	if a.probeID != a.selectedMCP {
		return nil
	}
	return a.probeRes.Tools
}

// openCall 打开调用弹窗,并尽量预填探测到的第一个工具。
func (a *App) openCall() {
	s, ok := a.findMCP(a.selectedMCP)
	if !ok {
		return
	}
	a.callServer = s.ID
	a.callTool = ""
	if tools := a.callTools(); len(tools) > 0 {
		a.callTool = tools[0].Name
	}
	a.callArgs = ""
	a.callFormErr = ""
	a.callText = ""
	a.callErr = ""
	a.callIsError = false
	a.callOpen = true
}

// submitCall 校验参数格式,通过后进入二次确认。返回 false 表示参数有问题,
// 弹窗应当保持打开(否则用户看不到错误)。
func (a *App) submitCall() bool {
	if strings.TrimSpace(a.callTool) == "" {
		a.callFormErr = "工具名不能为空;先探测一次可以得到工具列表"
		return false
	}
	if _, err := a.parseCallArgs(); err != nil {
		a.callFormErr = err.Error()
		return false
	}
	a.callFormErr = ""
	a.confirmCall = true
	return true
}

// parseCallArgs 把弹窗里的 JSON 文本解成参数对象(空文本 = 无参)。
func (a *App) parseCallArgs() (map[string]any, error) {
	raw := strings.TrimSpace(a.callArgs)
	if raw == "" {
		return nil, nil
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(raw), &args); err != nil {
		return nil, fmt.Errorf("参数不是合法 JSON 对象: %w", err)
	}
	return args, nil
}

// runCall 真正执行调用(只有二次确认后才会走到这里)。
func (a *App) runCall() {
	s, ok := a.findMCP(a.callServer)
	if !ok {
		a.fail(fmt.Errorf("MCP %q 已不在列表里", a.callServer))
		return
	}
	args, err := a.parseCallArgs()
	if err != nil {
		a.callFormErr = err.Error()
		return
	}
	tool := a.callTool
	timeout := time.Duration(a.cfg.CallTimeoutSec) * time.Second
	callFn := a.deps.CallFn
	if callFn == nil {
		callFn = probe.Call
	}
	a.callOpen = false
	runAsync(a, "调用 "+s.ID+"."+tool, func() (probe.CallResult, error) {
		return callFn(context.Background(), s, tool, args, timeout)
	}, func(res probe.CallResult, err error) {
		a.callServer = s.ID
		if err != nil {
			a.callErr = err.Error()
			if h := probe.HintOf(err); h != "" {
				a.callErr += "\n提示: " + h
			}
			a.lastErr = "调用 " + s.ID + "." + tool + " 失败: " + a.callErr
			return
		}
		a.callErr = ""
		a.callText = res.Text
		a.callIsError = res.IsError
		if res.IsError {
			a.lastErr = s.ID + "." + tool + " 返回 isError"
			return
		}
		a.succeed(fmt.Sprintf("已调用 %s.%s(%dms)", s.ID, tool, res.MS))
	})
}

// ---- 导入到库 --------------------------------------------------------------

// importSelectedMCP 把当前 MCP 的来源文件导入库(只对文件来源可用)。
func (a *App) importSelectedMCP() {
	s, ok := a.findMCP(a.selectedMCP)
	if !ok {
		return
	}
	if s.SourceKind != model.SourceKindFile || s.SourceFile == "" {
		a.fail(fmt.Errorf("%s 是库来源条目,不需要再导入", s.ID))
		return
	}
	src := s.SourceFile
	runAsync(a, "导入 MCP "+s.ID, func() (store.ImportResult, error) {
		return a.deps.Store.ImportMCPServersFromFile(src)
	}, func(res store.ImportResult, err error) {
		a.afterImport("MCP", src, res, err)
	})
}

// importSelectedSkill 把当前 SKILL 所在目录导入库。
func (a *App) importSelectedSkill() {
	s, ok := a.findSkill(a.selectedSk)
	if !ok {
		return
	}
	if s.Path == "" {
		a.fail(fmt.Errorf("%s 没有可读的路径", s.ID))
		return
	}
	dir := filepath.Dir(s.Path)
	runAsync(a, "导入 SKILL "+s.ID, func() (store.ImportResult, error) {
		return a.deps.Store.ImportSkillsFromDir(dir)
	}, func(res store.ImportResult, err error) {
		a.afterImport("SKILL", dir, res, err)
	})
}

// afterImport 把导入结果落到提示与库统计上。
func (a *App) afterImport(kind, path string, res store.ImportResult, err error) {
	if err != nil {
		a.fail(err)
		return
	}
	a.refreshLibrary()
	a.mergeLibrary()
	a.selectedMCP = keepOrPick(a.selectedMCP, mcpIDs(a.servers))
	a.selectedSk = keepOrPick(a.selectedSk, skillIDs(a.skills))
	a.pickDefaults()
	if res.Added == 0 && res.Updated == 0 {
		msg := fmt.Sprintf("%s 里没有找到可导入的 %s", path, kind)
		if len(res.Issues) > 0 {
			msg += fmt.Sprintf(",附带 %d 条 issue", len(res.Issues))
		}
		a.succeed(msg)
		return
	}
	msg := fmt.Sprintf("已导入 %s %s:新增 %d,更新 %d", kind, path, res.Added, res.Updated)
	if len(res.Issues) > 0 {
		msg += fmt.Sprintf(",附带 %d 条 issue", len(res.Issues))
	}
	a.succeed(msg)
}

// ---- 库页导入/导出 ---------------------------------------------------------

func (a *App) importMCPFile(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		a.fail(fmt.Errorf("先填 mcp.json 的绝对路径"))
		return
	}
	runAsync(a, "导入 mcp.json", func() (store.ImportResult, error) {
		return a.deps.Store.ImportMCPServersFromFile(path)
	}, func(res store.ImportResult, err error) {
		a.afterImport("MCP", path, res, err)
	})
}

func (a *App) importSkillDir(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		a.fail(fmt.Errorf("先填 skill 目录的绝对路径"))
		return
	}
	runAsync(a, "导入 skill 目录", func() (store.ImportResult, error) {
		return a.deps.Store.ImportSkillsFromDir(path)
	}, func(res store.ImportResult, err error) {
		a.afterImport("SKILL", path, res, err)
	})
}

// errSkillPickCanceled 只用于把"用户取消目录选择"与真正的失败区分开。
var errSkillPickCanceled = errors.New("skill directory pick canceled")

// pickSkillDir 让用户选一个技能目录并导入自建库。
//
// 原生目录选择框是阻塞调用,必须放在 runAsync 的 goroutine 里;选完直接在同一
// goroutine 里导入,避免"先选目录、再另起一个 busy 阶段"的双重状态。
func (a *App) pickSkillDir() {
	if a.deps.Store == nil {
		a.fail(errors.New("自建库没有打开,无法导入"))
		return
	}
	defaultPath := strings.TrimSpace(a.libSkillDir)
	var dir string
	runAsync(a, "选择 SKILL 目录", func() (store.ImportResult, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       "选择技能目录",
			ButtonLabel: "导入",
			DefaultPath: defaultPath,
			Directory:   true,
		})
		if err != nil {
			return store.ImportResult{}, err
		}
		if len(paths) == 0 {
			return store.ImportResult{}, errSkillPickCanceled
		}
		dir = paths[0]
		return a.deps.Store.ImportSkillsFromDir(dir)
	}, func(res store.ImportResult, err error) {
		if errors.Is(err, errSkillPickCanceled) {
			return // 取消不是失败,不弹错误
		}
		if dir != "" {
			a.libSkillDir = dir // 库页的导入框也记住上次选的目录
		}
		a.afterImport("SKILL", dir, res, err)
	})
}

func (a *App) exportMCPFile(dest string) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		a.fail(fmt.Errorf("先填导出目标(完整 mcp.json 路径)"))
		return
	}
	runAsync(a, "导出 mcp.json", func() (int, error) {
		return a.deps.Store.ExportMCPFile(dest)
	}, func(n int, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.refreshLibrary()
		a.succeed(fmt.Sprintf("已导出 %d 个 MCP 到 %s", n, dest))
	})
}

func (a *App) exportSkill(id, root string) {
	id = strings.TrimSpace(id)
	root = strings.TrimSpace(root)
	if id == "" || root == "" {
		a.fail(fmt.Errorf("导出 SKILL 需要 id 与目标父目录"))
		return
	}
	runAsync(a, "导出 SKILL "+id, func() (string, error) {
		return a.deps.Store.ExportSkill(id, root)
	}, func(dest string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.refreshLibrary()
		a.succeed("已导出 SKILL 到 " + dest)
	})
}

// validateSelectedSkill 重新从磁盘解析当前 SKILL,把最新 issue 写回快照。
// 只读一个文件,同步做完即可 —— 结果要立刻出现在详情里,不值得走异步。
func (a *App) validateSelectedSkill() {
	s, ok := a.findSkill(a.selectedSk)
	if !ok || s.Path == "" {
		return
	}
	fresh, err := skillmd.ParseFile(s.Path, s.Root, s.ID)
	if err != nil {
		a.fail(err)
		return
	}
	for i := range a.skills {
		if a.skills[i].ID == s.ID {
			a.skills[i] = fresh
			break
		}
	}
	errs, warns := issueCount(fresh.Issues)
	a.succeed(fmt.Sprintf("%s 校验完成:%d error / %d warn", s.ID, errs, warns))
}

// ---- 设置页 ----------------------------------------------------------------

// ensureDraft 在首次进入设置页时把当前配置拷成可编辑副本。
func (a *App) ensureDraft() {
	if a.draftReady {
		return
	}
	a.draft = cloneConfig(a.cfg)
	a.syncDraftNumbers()
	a.draftReady = true
}

// syncDraftNumbers 把生效配置里的四个数值写到设置页的输入框(它们绑在 float64 上)。
func (a *App) syncDraftNumbers() {
	a.draftProbe = float64(a.cfg.ProbeTimeoutSec)
	a.draftCall = float64(a.cfg.CallTimeoutSec)
	a.draftDepth = float64(a.cfg.MaxScanDepth)
	a.draftPort = float64(a.cfg.GatewayPort)
}

// cloneConfig 深拷贝三个路径切片。
//
// 必须深拷贝:Config 是值类型,但切片字段共享底层数组。草稿若直接
// a.draft = a.cfg,在设置页编辑某个路径就会同时改到 a.cfg,"放弃修改"也就
// 无从谈起;保存后 a.cfg 若再共享草稿的数组,同样会被后续编辑悄悄改掉。
func cloneConfig(c config.Config) config.Config {
	c.MCPFiles = append([]string(nil), c.MCPFiles...)
	c.SkillRoots = append([]string(nil), c.SkillRoots...)
	c.SearchRoots = append([]string(nil), c.SearchRoots...)
	return c
}

// saveSettings 把编辑副本写回 config.json 并按新配置刷新数据。
func (a *App) saveSettings() {
	oldPort := a.cfg.GatewayPort
	a.draft.ProbeTimeoutSec = int(math.Round(a.draftProbe))
	a.draft.CallTimeoutSec = int(math.Round(a.draftCall))
	a.draft.MaxScanDepth = int(math.Round(a.draftDepth))
	a.draft.GatewayPort = int(math.Round(a.draftPort))
	a.draft.Normalize()

	if err := config.Save(a.dataDir, a.draft); err != nil {
		a.fail(err)
		return
	}
	a.cfg = cloneConfig(a.draft)
	a.cfg.Normalize()
	// 保存后把输入框拉回生效值:框里若是被 Normalize 修正过的数(如 0 → 20),
	// 不回写的话看起来像"存进去了 0",页头却又不显示"未保存"。
	a.syncDraftNumbers()
	a.succeed("配置已保存到 " + config.Path(a.dataDir))
	if a.cfg.GatewayPort != oldPort {
		a.restartGateway()
	}
	a.reload()
}

// restartGateway 在端口变更后重建网关（旧端口先停，新端口再起）。
func (a *App) restartGateway() {
	old := a.gw
	if old == nil {
		a.startGateway()
		return
	}
	a.gw = nil
	go func() {
		_ = old.Stop()
		mygo.RunOnMain(func() {
			a.gwStatus = nil
			a.startGateway()
			a.invalidate()
		})
	}()
}
