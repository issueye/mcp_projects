// Package mcp 把 black_bear 的 MCP / SKILL 管理能力装配成 MCP 工具集,
// 让别的 agent 能查询、校验、试跑同一批配置。
//
// 约定与兄弟模块一致(见 mcp_projects/AGENTS.md 第 3 节):
// NewServer 构造、registerMCPTool 注册强类型工具、失败一律 toolError/toolErrorf,
// 不把业务失败变成 JSON-RPC error,让模型能自纠。
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/probe"
	"blackbear/internal/scan"
	"blackbear/internal/skillmd"
	"blackbear/internal/store"
)

// ServerVersion 是 MCP 服务器版本(version 子命令也用它)。
const ServerVersion = "0.1.0"

const serverName = "black-bear"

// Deps 是工具依赖的运行时组件。
//
// ProbeFn / CallFn 是探测能力的注入点:生产走 probe.Probe / probe.Call,
// 单测可注入替身,从而不需要真的起子进程或监听端口。
type Deps struct {
	Cfg     *config.Config
	DataDir string
	Store   *store.Store
	// Scanned 是启动时从 mcpFiles 扫描到的 server(来源=文件)。
	Scanned []model.MCPServer
	// Skills 是启动时从 skillRoots 扫描到的 skill(来源=目录)。
	Skills []model.Skill
	// ScanProblems 是启动时扫描遇到的问题(坏掉的 mcp.json、被跳过的条目、
	// 不存在的路径……),由 scan.Run 产出;bb_status 与管理台设置页会把它亮出来,
	// 免得列表悄悄少几项而没人知道。
	ScanProblems []scan.Problem

	ProbeFn func(ctx context.Context, srv model.MCPServer, timeout time.Duration) (probe.ProbeResult, error)
	CallFn  func(ctx context.Context, srv model.MCPServer, tool string, args map[string]any, timeout time.Duration) (probe.CallResult, error)
}

// instructions 是服务器自我介绍:写清用途与安全流程。
// 放在 initialize 的 instructions 里,客户端通常会带进系统提示词。
const instructions = `black_bear 是本机 MCP server 与 Agent SKILL 的集中管理台。

用途:浏览/校验/搜索本机的 MCP 配置(如 ~/.adago/mcp.json)与 SKILL 目录,
并**真的连接** MCP server 列出工具、手动调用工具试跑。

推荐安全流程(不要跳步):
1. bb_status —— 先看数据目录、配置摘要、库统计,确认你在管哪一份数据;
2. bb_scan —— 扫描指定 mcp.json 或 skill 目录,只看发现项,不写库;
3. bb_mcp_list / bb_skill_list —— 列出可用的 MCP 与 SKILL(支持 id 前缀过滤);
4. bb_mcp_probe —— 连接该 MCP 并列出它的真实工具;注意这会**启动子进程**(stdio)或
   建立 HTTP 连接,属于有副作用的动作;
5. bb_mcp_call —— 调用某个 MCP 的某个工具。这一步会**真的执行那个工具的副作用**
   (可能写文件、发起网络请求、操作浏览器等),因此必须传 confirm:true 才会执行;
   不传则返回 confirm_required,这是设计上的二次确认,不要试图绕过。

写库/写盘同样需要确认:
- bb_import(把 mcp.json 或 skill 目录导入自建库)-> 需 confirm:true;
- bb_export(把库导出成 mcp.json 或 skill 目录)-> 需 confirm:true。
两者都会先备份旧文件为 *.bak-<时间戳>,失败可回退。

只读工具(可放心调用):bb_status、bb_scan、bb_mcp_list、bb_skill_list、
bb_skill_search、bb_skill_read、bb_validate。

失败一律以 isError + 稳定错误码返回(如 confirm_required / probe.timeout /
not_found),不会中断会话;按提示修正参数后重试即可。`

// NewServer 创建配置好全部 11 个工具的 MCP 服务器。
func NewServer(d Deps) *server.MCPServer {
	srv := server.NewMCPServer(serverName, ServerVersion,
		server.WithInstructions(instructions),
		server.WithRecovery(),
	)
	registerTools(srv, d)
	return srv
}

// 风险标注(与 SPEC 5.6 表的"风险标注"列一一对应)。
//
// mcp-go 的 mcpgo.NewTool 默认把每个工具标成 readOnly=false / destructive=true
// (见 mcp-go v0.52.0 mcp/tools.go 的 NewTool),这对只读工具是错的 —— 模型会
// 因为"破坏性"而不敢调用、或反复要求确认。所以这里显式覆盖。
//
// annotations 构造一组风险标注。readOnly=不改环境;destructive=可能有破坏性更新;
// idempotent=同参重复调用无额外影响;openWorld=会与外部实体交互。
func annotations(readOnly, destructive, idempotent, openWorld bool) *mcpgo.ToolAnnotation {
	return &mcpgo.ToolAnnotation{
		ReadOnlyHint:    mcpgo.ToBoolPtr(readOnly),
		DestructiveHint: mcpgo.ToBoolPtr(destructive),
		IdempotentHint:  mcpgo.ToBoolPtr(idempotent),
		OpenWorldHint:   mcpgo.ToBoolPtr(openWorld),
	}
}

// readOnlyAnnotations 给 7 个纯只读工具:不改环境、不算破坏、重复调用无副作用、不碰外部世界。
func readOnlyAnnotations() *mcpgo.ToolAnnotation {
	return annotations(true, false, true, false)
}

func registerTools(s *server.MCPServer, d Deps) {
	registerMCPTool(s, &Tool{
		Name:        "bb_status",
		Description: "只读。返回数据目录、配置文件路径、配置摘要、缺省的 mcp 文件里哪些未找到,以及自建库统计(条目数/备份数)。",
		Annotations: readOnlyAnnotations(),
	}, statusTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_scan",
		Description: "只读。扫描指定的 mcp.json 或 skill 目录,返回发现项与 issue,不写库。path 结尾是 .json 按 mcp 文件解析,是目录则递归找 SKILL.md。",
		Annotations: readOnlyAnnotations(),
	}, scanTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_mcp_list",
		Description: "只读。列出可用的 MCP server(库来源 + 文件来源),支持 id 前缀过滤;展示 transport/command/url/来源。",
		Annotations: readOnlyAnnotations(),
	}, mcpListTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_mcp_probe",
		Description: "连接指定 MCP 并列出它的真实工具(名称/说明/输入 schema)。注意:stdio 传输会**启动子进程**,HTTP 传输会建立网络连接,属有副作用的动作;超时会杀子进程,不留孤儿。",
		// 会起子进程/建连接(openWorld),但不改任何配置,所以不算破坏性。
		Annotations: annotations(false, false, false, true),
	}, mcpProbeTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_mcp_call",
		Description: "在指定 MCP 上调用它的某个工具并返回结果。**必须传 confirm:true 才执行**——这会真的触发那个工具的副作用。未传 confirm 时返回 confirm_required。",
		// 真的执行对方的工具,可能写文件/发网络请求 —— 标为破坏性。
		Annotations: annotations(false, true, false, true),
	}, mcpCallTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_skill_list",
		Description: "只读。列出可用的 SKILL(目录来源 + 库来源),支持 id 前缀过滤;返回 name/description/路径/大小/issue 数。",
		Annotations: readOnlyAnnotations(),
	}, skillListTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_skill_search",
		Description: "只读。按关键词搜索 SKILL 的 name / description / 正文,返回命中条目与片段。",
		Annotations: readOnlyAnnotations(),
	}, skillSearchTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_skill_read",
		Description: "只读。读某个 SKILL 的正文,支持 offset/limit 按行切片(大文件分段读)。",
		Annotations: readOnlyAnnotations(),
	}, skillReadTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_validate",
		Description: "只读。校验一个或全部 SKILL,返回 issue 列表(error/warn/info 与稳定错误码,如 skill.name_missing)。",
		Annotations: readOnlyAnnotations(),
	}, validateTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_import",
		Description: "把 mcp.json 或 skill 目录导入自建库(按 id 去重,已存在则更新)。写库操作:**需 confirm:true**;旧库文件会先备份为 *.bak-<时间戳>。",
		// 写库但会先备份、不删除既有数据,不算破坏性;重复导入会改库内容,故不幂等。
		Annotations: annotations(false, false, false, false),
	}, importTool(d))

	registerMCPTool(s, &Tool{
		Name:        "bb_export",
		Description: "把自建库导出成 mcp.json 或某个 SKILL 目录。写盘操作:**需 confirm:true**;目标已存在时先备份为 *.bak-<时间戳>。",
		// 写盘但先备份、不改库内容,不算破坏性;重复导出覆盖同一文件,不幂等。
		Annotations: annotations(false, false, false, false),
	}, exportTool(d))
}

// ---------------- 公共辅助 ----------------

// cfg 返回生效配置(未注入时用缺省值),避免 nil 解引用。
func (d Deps) cfg() config.Config {
	if d.Cfg != nil {
		return *d.Cfg
	}
	return config.Defaults()
}

// probeTimeout 算出探测超时:入参 > 0 时优先,否则用配置缺省。
func (d Deps) probeTimeout(sec int) time.Duration {
	if sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if c := d.cfg(); c.ProbeTimeoutSec > 0 {
		return time.Duration(c.ProbeTimeoutSec) * time.Second
	}
	return probe.DefaultTimeout
}

// callTimeout 算出调用超时。
func (d Deps) callTimeout(sec int) time.Duration {
	if sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if c := d.cfg(); c.CallTimeoutSec > 0 {
		return time.Duration(c.CallTimeoutSec) * time.Second
	}
	return probe.DefaultCallTimeout
}

// doProbe 走注入的 ProbeFn,缺省用真实 probe.Probe。
func (d Deps) doProbe(ctx context.Context, srv model.MCPServer, timeout time.Duration) (probe.ProbeResult, error) {
	if d.ProbeFn != nil {
		return d.ProbeFn(ctx, srv, timeout)
	}
	return probe.Probe(ctx, srv, timeout)
}

// doCall 走注入的 CallFn,缺省用真实 probe.Call。
func (d Deps) doCall(ctx context.Context, srv model.MCPServer, tool string, args map[string]any, timeout time.Duration) (probe.CallResult, error) {
	if d.CallFn != nil {
		return d.CallFn(ctx, srv, tool, args, timeout)
	}
	return probe.Call(ctx, srv, tool, args, timeout)
}

// libraryMCP 读库里的 MCP;Store 为 nil 或读失败时返回空(不掩盖错误,另由调用方报)。
func (d Deps) libraryMCP() ([]model.MCPServer, error) {
	if d.Store == nil {
		return nil, nil
	}
	return d.Store.ListMCPServers("")
}

// findMCP 按 id 找 MCP。文件来源优先(那是被 MCP 客户端真正加载的配置),
// 其次是自建库里的副本;两边都按 id 大小写不敏感匹配。
func (d Deps) findMCP(id string) (model.MCPServer, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return model.MCPServer{}, false
	}
	for _, m := range d.Scanned {
		if strings.EqualFold(m.ID, id) {
			return m, true
		}
	}
	lib, err := d.libraryMCP()
	if err != nil {
		return model.MCPServer{}, false
	}
	for _, m := range lib {
		if strings.EqualFold(m.ID, id) {
			return m, true
		}
	}
	return model.MCPServer{}, false
}

// mergeMCP 合并文件来源与库来源,按 id 去重(文件优先),按 id 排序。
func (d Deps) mergeMCP(idPrefix string) []model.MCPServer {
	prefix := strings.ToLower(strings.TrimSpace(idPrefix))
	seen := map[string]int{}
	out := []model.MCPServer{}

	add := func(list []model.MCPServer) {
		for _, m := range list {
			key := strings.ToLower(m.ID)
			if prefix != "" && !strings.HasPrefix(key, prefix) {
				continue
			}
			if i, ok := seen[key]; ok {
				// 文件来源已经占位时,不覆盖它(文件才是真实配置)。
				if out[i].SourceKind == model.SourceKindFile {
					continue
				}
				out[i] = m
				continue
			}
			seen[key] = len(out)
			out = append(out, m)
		}
	}
	add(d.Scanned)
	if lib, err := d.libraryMCP(); err == nil {
		add(lib)
	}

	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out
}

// mergeSkills 合并目录来源与库来源的 SKILL,按 id 去重(目录优先),按 id 排序。
// 返回值不含正文(正文按需读,避免列表接口过大)。
func (d Deps) mergeSkills(idPrefix string) ([]model.Skill, error) {
	prefix := strings.ToLower(strings.TrimSpace(idPrefix))
	seen := map[string]int{}
	out := []model.Skill{}

	for _, sk := range d.Skills {
		key := strings.ToLower(sk.ID)
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			continue
		}
		item := sk
		item.Body = "" // 列表不带正文
		if i, ok := seen[key]; ok {
			out[i] = item
			continue
		}
		seen[key] = len(out)
		out = append(out, item)
	}

	if d.Store != nil {
		libSkills, err := d.Store.ListSkills("")
		if err != nil {
			return nil, err
		}
		for _, sk := range libSkills {
			key := strings.ToLower(sk.ID)
			if prefix != "" && !strings.HasPrefix(key, prefix) {
				continue
			}
			if _, ok := seen[key]; ok {
				continue // 目录来源优先
			}
			seen[key] = len(out)
			out = append(out, sk)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID)
	})
	return out, nil
}

// loadSkillBody 取某个 skill 的正文:目录来源优先用启动时读进内存的那份,
// 库来源直接读库内副本(ListSkills 给的 Path 就指向它)。找不到 id 时 ok=false。
//
// 不走 Store.ReadSkillBody:它每调一次就把 library.json 整个重新读一遍、解析
// 一遍;而搜正文时每个候选 skill 都要取一次正文,库越大白费的解析越多。
func (d Deps) loadSkillBody(id string) (model.Skill, string, bool) {
	id = strings.TrimSpace(id)

	for _, sk := range d.Skills {
		if strings.EqualFold(sk.ID, id) {
			if sk.Body != "" {
				return sk, sk.Body, true
			}
			fresh, err := skillmd.ReadBody(sk.Path)
			if err == nil {
				return sk, fresh, true
			}
			return sk, sk.Body, true
		}
	}

	if d.Store == nil {
		return model.Skill{}, "", false
	}
	libs, err := d.Store.ListSkills("")
	if err != nil {
		return model.Skill{}, "", false
	}
	for _, sk := range libs {
		if strings.EqualFold(sk.ID, id) {
			body, err := skillmd.ReadBody(sk.Path)
			if err != nil {
				return model.Skill{}, "", false
			}
			return sk, body, true
		}
	}
	return model.Skill{}, "", false
}

// skillBody 取 sk 的正文,搜正文用。sk 来自 mergeSkills:目录来源在 d.Skills 里
// 有一份带正文的副本,库来源的 Path 指向库内副本。读不到就当没有正文。
func (d Deps) skillBody(sk model.Skill) string {
	for _, s := range d.Skills {
		if strings.EqualFold(s.ID, sk.ID) && s.Body != "" {
			return s.Body
		}
	}
	if sk.Path == "" {
		return ""
	}
	if body, err := skillmd.ReadBody(sk.Path); err == nil {
		return body
	}
	return ""
}

// ---------------- bb_status ----------------

type statusIn struct{}

type configSummary struct {
	MCPFiles        []string `json:"mcpFiles"`
	SkillRoots      []string `json:"skillRoots"`
	SearchRoots     []string `json:"searchRoots"`
	ProbeTimeoutSec int      `json:"probeTimeoutSec"`
	CallTimeoutSec  int      `json:"callTimeoutSec"`
	MaxScanDepth    int      `json:"maxScanDepth"`
	GatewayPort     int      `json:"gatewayPort"`
}

type statusOut struct {
	Version         string        `json:"version"`
	DataDir         string        `json:"dataDir"`
	ConfigPath      string        `json:"configPath"`
	Config          configSummary `json:"config"`
	MissingMCPFiles []string      `json:"missingMcpFiles"`
	// ScanProblems 是启动时扫描遇到的问题;missing=true 的只是缺省候选里不存在的路径。
	ScanProblems  []scan.Problem `json:"scanProblems"`
	LibraryMCP    int            `json:"libraryMcpServers"`
	LibrarySkills int            `json:"librarySkills"`
	Backups       int            `json:"libraryBackups"`
	ScannedMCP    int            `json:"scannedMcpServers"`
	ScannedSkills int            `json:"scannedSkills"`
}

func statusTool(d Deps) Handler[statusIn, statusOut] {
	return func(ctx context.Context, _ statusIn) (*CallToolResult, statusOut, error) {
		cfg := d.cfg()
		cfg.Normalize()

		out := statusOut{
			Version:         ServerVersion,
			DataDir:         d.DataDir,
			ConfigPath:      config.Path(d.DataDir),
			MissingMCPFiles: []string{},
			ScanProblems:    []scan.Problem{},
			ScannedMCP:      len(d.Scanned),
			ScannedSkills:   len(d.Skills),
			Config: configSummary{
				MCPFiles:        nonNil(cfg.MCPFiles),
				SkillRoots:      nonNil(cfg.SkillRoots),
				SearchRoots:     nonNil(cfg.SearchRoots),
				ProbeTimeoutSec: cfg.ProbeTimeoutSec,
				CallTimeoutSec:  cfg.CallTimeoutSec,
				MaxScanDepth:    cfg.MaxScanDepth,
				GatewayPort:     cfg.GatewayPort,
			},
		}

		if d.DataDir != "" {
			out.MissingMCPFiles = nonNil(config.MissingMCPFiles(cfg))
		}
		if d.ScanProblems != nil {
			out.ScanProblems = d.ScanProblems
		}

		if d.Store != nil {
			st, err := d.Store.Stats()
			if err != nil {
				return failWith[statusOut](out, "library_unreadable",
					"库文件读取失败: "+err.Error(),
					"检查 "+d.Store.Path()+" 是否为合法 JSON")
			}
			out.LibraryMCP = st.MCPServers
			out.LibrarySkills = st.Skills
			out.Backups = st.Backups
		}

		var sb strings.Builder
		fmt.Fprintf(&sb, "black_bear %s\n", ServerVersion)
		fmt.Fprintf(&sb, "数据目录: %s\n", out.DataDir)
		fmt.Fprintf(&sb, "配置文件: %s\n", out.ConfigPath)
		fmt.Fprintf(&sb, "超时: 探测 %ds / 调用 %ds;扫描深度 %d;网关端口 %d\n",
			out.Config.ProbeTimeoutSec, out.Config.CallTimeoutSec, out.Config.MaxScanDepth, out.Config.GatewayPort)
		fmt.Fprintf(&sb, "mcp 文件 %d 个(未找到 %d 个)\n", len(out.Config.MCPFiles), len(out.MissingMCPFiles))
		fmt.Fprintf(&sb, "库: %d 个 MCP / %d 个 SKILL / %d 个备份\n",
			out.LibraryMCP, out.LibrarySkills, out.Backups)
		fmt.Fprintf(&sb, "本次扫描: %d 个 MCP / %d 个 SKILL", out.ScannedMCP, out.ScannedSkills)
		if len(out.MissingMCPFiles) > 0 {
			fmt.Fprintf(&sb, "\n未找到的 mcp 文件:\n- %s", strings.Join(out.MissingMCPFiles, "\n- "))
		}
		// 文字里只强调"配置里有、实际没用上"的那些:列表因此少了条目,
		// 不说一声的话模型会以为机器上就是没有。
		if problems := activeProblems(out.ScanProblems); len(problems) > 0 {
			fmt.Fprintf(&sb, "\n注意:扫描时有 %d 处配置没能用上(列表里因此缺少条目):", len(problems))
			for _, p := range problems {
				fmt.Fprintf(&sb, "\n- %s", p.Path)
				if p.Message != "" {
					fmt.Fprintf(&sb, ":%s", firstLine(p.Message))
				}
				for _, it := range p.Issues {
					fmt.Fprintf(&sb, "\n  [%s] %s: %s", it.Level, it.Code, it.Message)
				}
			}
		}
		return textResult(sb.String()), out, nil
	}
}

// activeProblems 过滤掉"路径不存在"的条目:缺省候选里本来就有不存在的,
// 它们已经由 MissingMCPFiles 单列,不算扫描出了问题。
func activeProblems(problems []scan.Problem) []scan.Problem {
	var out []scan.Problem
	for _, p := range problems {
		if !p.Missing {
			out = append(out, p)
		}
	}
	return out
}

func firstLine(s string) string {
	return strings.SplitN(s, "\n", 2)[0]
}

// nonNil 保证切片不为 nil(输出 schema 要求数组而非 null)。
func nonNil(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// ---------------- bb_scan ----------------

type scanIn struct {
	Path string `json:"path" jsonschema:"要扫描的绝对路径:.json 结尾按 mcp 文件解析,目录则递归找 SKILL.md"`
	Kind string `json:"kind,omitempty" jsonschema:"auto|mcp|skill,默认 auto(按 path 形态判断)"`
}

type scanOut struct {
	Path       string        `json:"path"`
	Kind       string        `json:"kind"`
	MCPCount   int           `json:"mcpCount"`
	SkillCount int           `json:"skillCount"`
	Servers    []mcpView     `json:"servers"`
	Skills     []model.Skill `json:"skills"`
	Issues     []model.Issue `json:"issues"`
}

func scanTool(d Deps) Handler[scanIn, scanOut] {
	return func(ctx context.Context, in scanIn) (*CallToolResult, scanOut, error) {
		path := strings.TrimSpace(in.Path)
		out := scanOut{
			Path:    path,
			Servers: []mcpView{},
			Skills:  []model.Skill{},
			Issues:  []model.Issue{},
		}
		if path == "" {
			return failWith[scanOut](out, "bad_request", "path 不能为空",
				"传一个 mcp.json 或 skill 目录的绝对路径")
		}

		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		if kind == "" || kind == "auto" {
			kind = "skill"
			if strings.HasSuffix(strings.ToLower(path), ".json") {
				kind = "mcp"
			}
		}

		var sb strings.Builder
		switch kind {
		case "mcp":
			servers, issues, err := scan.ParseMCPFile(path)
			if err != nil {
				return failWith[scanOut](out, "scan_failed", err.Error(),
					"确认该路径是合法的 mcp.json(读不到或 JSON 语法坏都会失败)")
			}
			out.Servers = toMCPViews(servers)
			out.Issues = nonNilIssues(issues)
			out.MCPCount = len(out.Servers)
			fmt.Fprintf(&sb, "扫描 %s:%d 个 MCP server, %d 条 issue", path, out.MCPCount, len(out.Issues))
			for _, m := range out.Servers {
				fmt.Fprintf(&sb, "\n- %s [%s] %s", m.ID, m.Transport, describeEndpoint(m))
			}
		case "skill":
			cfg := d.cfg()
			skills, err := scan.ScanSkillRoot(path, cfg.MaxScanDepth)
			if err != nil {
				return failWith[scanOut](out, "scan_failed", err.Error(),
					"确认该路径存在且是目录;skill 根必须是目录")
			}
			out.Skills = nonNilSkills(skills)
			out.SkillCount = len(out.Skills)
			for _, sk := range out.Skills {
				out.Issues = append(out.Issues, sk.Issues...)
			}
			out.Issues = nonNilIssues(out.Issues)
			fmt.Fprintf(&sb, "扫描 %s:%d 个 SKILL, %d 条 issue", path, out.SkillCount, len(out.Issues))
			for _, sk := range out.Skills {
				fmt.Fprintf(&sb, "\n- %s(%s)", sk.ID, sk.Path)
			}
		default:
			return failWith[scanOut](out, "bad_request",
				"未知的 kind: "+in.Kind, "kind 只能是 auto / mcp / skill")
		}
		out.Kind = kind

		if len(out.Issues) > 0 {
			sb.WriteString("\n问题:")
			for _, it := range out.Issues {
				fmt.Fprintf(&sb, "\n- [%s] %s: %s", it.Level, it.Code, it.Message)
				if it.Hint != "" {
					sb.WriteString("(提示:" + it.Hint + ")")
				}
			}
		}
		sb.WriteString("\n(本次扫描只读,未写入库)")
		return textResult(sb.String()), out, nil
	}
}

// mcpView 是给模型看的 MCP 配置视图。
//
// 为什么不直接输出 model.MCPServer:它带 Env 的**值**。工具结果会进模型上下文
// 与可能的会话日志,把 token 原文放进去等于泄漏;UI 侧一直是打码的,两侧必须一致。
// 需要真实值只有导出(store.ExportMCPFile)这一条路,那是明确的写盘动作。
type mcpView struct {
	ID         string   `json:"id"`
	Transport  string   `json:"transport"`
	Command    string   `json:"command,omitempty"`
	Args       []string `json:"args,omitempty"`
	EnvKeys    []string `json:"envKeys,omitempty"`
	URL        string   `json:"url,omitempty"`
	Enabled    *bool    `json:"enabled,omitempty"`
	SourceFile string   `json:"sourceFile,omitempty"`
	SourceKind string   `json:"sourceKind,omitempty"`
}

// toMCPView 把一条配置压成可安全外发的视图:env 只留键名。
func toMCPView(m model.MCPServer) mcpView {
	return mcpView{
		ID:         m.ID,
		Transport:  m.Transport,
		Command:    m.Command,
		Args:       m.Args,
		EnvKeys:    envKeyList(m.Env),
		URL:        m.URL,
		Enabled:    m.Enabled,
		SourceFile: m.SourceFile,
		SourceKind: m.SourceKind,
	}
}

// toMCPViews 批量转换;返回非 nil 切片,满足输出 schema 的数组约束。
func toMCPViews(in []model.MCPServer) []mcpView {
	out := make([]mcpView, 0, len(in))
	for _, m := range in {
		out = append(out, toMCPView(m))
	}
	return out
}

// describeEndpoint 给列表输出一句 endpoint 描述(env 只列键名,不泄漏值)。
func describeEndpoint(m mcpView) string {
	switch m.Transport {
	case model.TransportStdio:
		s := m.Command
		if len(m.Args) > 0 {
			s += " " + strings.Join(m.Args, " ")
		}
		return s
	default:
		if len(m.EnvKeys) > 0 {
			// 不打印 env 值;键名有助判断配置是否缺失。
			return m.URL + "(env 键:" + strings.Join(m.EnvKeys, ",") + ")"
		}
		return m.URL
	}
}

func envKeyList(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func nonNilSkills(in []model.Skill) []model.Skill {
	if in == nil {
		return []model.Skill{}
	}
	return in
}

func nonNilIssues(in []model.Issue) []model.Issue {
	if in == nil {
		return []model.Issue{}
	}
	return in
}

// ---------------- bb_mcp_list ----------------

type mcpListIn struct {
	IDPrefix string `json:"idPrefix,omitempty" jsonschema:"按 id 前缀过滤(大小写不敏感);留空列出全部"`
}

type mcpListOut struct {
	Count   int       `json:"count"`
	Servers []mcpView `json:"servers"`
}

func mcpListTool(d Deps) Handler[mcpListIn, mcpListOut] {
	return func(ctx context.Context, in mcpListIn) (*CallToolResult, mcpListOut, error) {
		servers := toMCPViews(d.mergeMCP(in.IDPrefix))
		out := mcpListOut{Count: len(servers), Servers: servers}
		if out.Count == 0 {
			return textResult("没有匹配的 MCP server。用 bb_scan 扫描 mcp.json,或用 bb_import 导入到库。"), out, nil
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "共 %d 个 MCP server:\n", out.Count)
		for _, m := range out.Servers {
			enabled := "未指定"
			if m.Enabled != nil {
				if *m.Enabled {
					enabled = "启用"
				} else {
					enabled = "停用"
				}
			}
			desc := describeEndpoint(m)
			fmt.Fprintf(&sb, "- %s [%s] %s(%s, %s)\n", m.ID, m.Transport, desc, enabled, m.SourceKind)
		}
		return textResult(strings.TrimRight(sb.String(), "\n")), out, nil
	}
}

// ---------------- bb_mcp_probe ----------------

type mcpProbeIn struct {
	ID         string `json:"id" jsonschema:"MCP server 的 id(bb_mcp_list 可查)"`
	TimeoutSec int    `json:"timeoutSec,omitempty" jsonschema:"探测超时(秒);留空用配置里的 probeTimeoutSec"`
}

type mcpProbeOut struct {
	OK              bool             `json:"ok"`
	ServerID        string           `json:"serverId"`
	ServerInfo      probe.ServerInfo `json:"serverInfo"`
	ProtocolVersion string           `json:"protocolVersion,omitempty"`
	Tools           []probe.ToolInfo `json:"tools"`
	Count           int              `json:"count"`
	MS              int64            `json:"ms"`
	ErrText         string           `json:"errText,omitempty"`
	StderrTail      string           `json:"stderrTail,omitempty"`
}

func mcpProbeTool(d Deps) Handler[mcpProbeIn, mcpProbeOut] {
	return func(ctx context.Context, in mcpProbeIn) (*CallToolResult, mcpProbeOut, error) {
		out := mcpProbeOut{Tools: []probe.ToolInfo{}}
		srv, ok := d.findMCP(in.ID)
		if !ok {
			out.ServerID = in.ID
			return failWith[mcpProbeOut](out, "not_found",
				"找不到 id 为 "+in.ID+" 的 MCP server",
				"先 bb_mcp_list 查看可用 id;若配置在文件里,先 bb_scan 扫一遍")
		}
		out.ServerID = srv.ID

		res, err := d.doProbe(ctx, srv, d.probeTimeout(in.TimeoutSec))
		out.Tools = nonNilTools(res.Tools)
		out.Count = len(out.Tools)
		out.MS = res.MS

		if err != nil {
			out.OK = false
			out.ErrText = res.ErrText
			if out.ErrText == "" {
				out.ErrText = err.Error()
			}
			out.StderrTail = res.StderrTail
			code := probe.CodeOf(err)
			if code == "" {
				code = "probe_failed"
			}
			return failWith[mcpProbeOut](out, code, out.ErrText, probe.HintOf(err))
		}

		out.OK = res.OK
		out.ServerInfo = res.ServerInfo
		out.ProtocolVersion = res.ProtocolVersion

		var sb strings.Builder
		fmt.Fprintf(&sb, "已连接 %s(%s %s),协议 %s,列出 %d 个工具,耗时 %dms",
			srv.ID, res.ServerInfo.Name, res.ServerInfo.Version, res.ProtocolVersion, out.Count, out.MS)
		for _, t := range out.Tools {
			fmt.Fprintf(&sb, "\n- %s:%s", t.Name, t.Description)
		}
		if res.StderrTail != "" {
			sb.WriteString("\n[stderr 尾部]\n" + res.StderrTail)
		}
		return textResult(sb.String()), out, nil
	}
}

func nonNilTools(in []probe.ToolInfo) []probe.ToolInfo {
	if in == nil {
		return []probe.ToolInfo{}
	}
	return in
}

// ---------------- bb_mcp_call ----------------

type mcpCallIn struct {
	ID         string         `json:"id" jsonschema:"MCP server 的 id(bb_mcp_list 可查)"`
	Tool       string         `json:"tool" jsonschema:"要调用的工具名(先用 bb_mcp_probe 列出)"`
	Args       map[string]any `json:"args,omitempty" jsonschema:"传给该工具的 JSON 参数对象"`
	Confirm    *bool          `json:"confirm,omitempty" jsonschema:"必须显式传 true 才会真正执行;这会触发该工具的副作用"`
	TimeoutSec int            `json:"timeoutSec,omitempty" jsonschema:"调用超时(秒);留空用配置里的 callTimeoutSec"`
}

type mcpCallOut struct {
	ServerID   string         `json:"serverId"`
	Tool       string         `json:"tool"`
	IsError    bool           `json:"isError"`
	Text       string         `json:"text"`
	Structured map[string]any `json:"structured,omitempty"`
	MS         int64          `json:"ms"`
}

func mcpCallTool(d Deps) Handler[mcpCallIn, mcpCallOut] {
	return func(ctx context.Context, in mcpCallIn) (*CallToolResult, mcpCallOut, error) {
		out := mcpCallOut{ServerID: in.ID, Tool: in.Tool}

		// 二次确认:不传或传 false 一律拒绝,绝不"默认执行"。
		if in.Confirm == nil || !*in.Confirm {
			return failWith[mcpCallOut](out, "confirm_required",
				"调用 MCP 工具需要 confirm=true",
				"该操作会真的执行 "+in.Tool+" 的副作用;先 bb_mcp_probe 确认工具与参数 schema,再带 confirm:true 重试")
		}

		srv, ok := d.findMCP(in.ID)
		if !ok {
			return failWith[mcpCallOut](out, "not_found",
				"找不到 id 为 "+in.ID+" 的 MCP server",
				"先 bb_mcp_list 查看可用 id")
		}
		out.ServerID = srv.ID

		if strings.TrimSpace(in.Tool) == "" {
			return failWith[mcpCallOut](out, "bad_request", "tool 不能为空",
				"先用 bb_mcp_probe 列出该 MCP 有哪些工具")
		}

		res, err := d.doCall(ctx, srv, in.Tool, in.Args, d.callTimeout(in.TimeoutSec))
		out.MS = res.MS
		if err != nil {
			code := probe.CodeOf(err)
			if code == "" {
				code = "call_failed"
			}
			return failWith[mcpCallOut](out, code, err.Error(), probe.HintOf(err))
		}

		out.IsError = res.IsError
		out.Text = res.Text

		// StructuredContent 只有在是对象时才能进 map 字段(输出 schema 是 object);
		// 其它形态(数组/标量)序列化后追加到 text,不丢信息。
		if res.Structured != nil {
			if m, ok := res.Structured.(map[string]any); ok {
				out.Structured = m
			} else if raw, merr := json.Marshal(res.Structured); merr == nil {
				out.Text = strings.TrimRight(out.Text, "\n") + "\n[structured] " + string(raw)
			}
		}

		text := out.Text
		if out.IsError {
			// 工具自身报错时仍返回 isError 结果,但保留文本让模型看到原因。
			if text == "" {
				text = "工具返回 isError,但没有文本内容"
			}
			return failWith[mcpCallOut](out, "tool_returned_error", text,
				"阅读上面的错误文本修正参数;若参数不确定先用 bb_mcp_probe 看 schema")
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "已调用 %s.%s(耗时 %dms)", srv.ID, in.Tool, out.MS)
		if text != "" {
			sb.WriteString("\n" + text)
		}
		return textResult(sb.String()), out, nil
	}
}

// ---------------- bb_skill_list ----------------

type skillListIn struct {
	IDPrefix string `json:"idPrefix,omitempty" jsonschema:"按 id 前缀过滤;留空列出全部"`
}

type skillSummary struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Path        string        `json:"path"`
	Root        string        `json:"root,omitempty"`
	Size        int64         `json:"size"`
	IssueCount  int           `json:"issueCount"`
	Issues      []model.Issue `json:"issues"`
}

type skillListOut struct {
	Count  int            `json:"count"`
	Skills []skillSummary `json:"skills"`
}

func skillListTool(d Deps) Handler[skillListIn, skillListOut] {
	return func(ctx context.Context, in skillListIn) (*CallToolResult, skillListOut, error) {
		skills, err := d.mergeSkills(in.IDPrefix)
		if err != nil {
			return failWith[skillListOut](skillListOut{Skills: []skillSummary{}},
				"library_unreadable", "库文件读取失败: "+err.Error(), "检查 library.json 是否为合法 JSON")
		}
		out := skillListOut{Count: len(skills), Skills: []skillSummary{}}
		for _, sk := range skills {
			out.Skills = append(out.Skills, skillSummary{
				ID: sk.ID, Name: sk.Name, Description: sk.Description,
				Path: sk.Path, Root: sk.Root, Size: sk.Size,
				IssueCount: len(sk.Issues), Issues: nonNilIssues(sk.Issues),
			})
		}
		if out.Count == 0 {
			return textResult("没有匹配的 SKILL。用 bb_scan 扫描 skill 目录,或用 bb_import 导入到库。"), out, nil
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "共 %d 个 SKILL:\n", out.Count)
		for _, sk := range out.Skills {
			warn := ""
			if sk.IssueCount > 0 {
				warn = fmt.Sprintf(", %d 条 issue", sk.IssueCount)
			}
			fmt.Fprintf(&sb, "- %s:%s(%s%s)\n", sk.ID, sk.Description, sk.Path, warn)
		}
		return textResult(strings.TrimRight(sb.String(), "\n")), out, nil
	}
}

// ---------------- bb_skill_search ----------------

type skillSearchIn struct {
	Query string `json:"query" jsonschema:"关键词,匹配 name / description / 正文(大小写不敏感)"`
	Limit int    `json:"limit,omitempty" jsonschema:"最多返回条数,默认 20"`
}

type skillHit struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Snippet     string `json:"snippet"`
}

type skillSearchOut struct {
	Count int        `json:"count"`
	Hits  []skillHit `json:"hits"`
}

func skillSearchTool(d Deps) Handler[skillSearchIn, skillSearchOut] {
	return func(ctx context.Context, in skillSearchIn) (*CallToolResult, skillSearchOut, error) {
		q := strings.TrimSpace(in.Query)
		out := skillSearchOut{Hits: []skillHit{}}
		if q == "" {
			return failWith[skillSearchOut](out, "bad_request", "query 不能为空",
				"传一个关键词,如「pdf」「提交」「mcp」")
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 20
		}

		skills, err := d.mergeSkills("")
		if err != nil {
			return failWith[skillSearchOut](out, "library_unreadable",
				"库文件读取失败: "+err.Error(), "检查 library.json 是否为合法 JSON")
		}

		lower := strings.ToLower(q)
		for _, sk := range skills {
			snippet, hit := matchSkill(d, sk, lower)
			if !hit {
				continue
			}
			out.Hits = append(out.Hits, skillHit{
				ID: sk.ID, Name: sk.Name, Description: sk.Description,
				Path: sk.Path, Snippet: snippet,
			})
			if len(out.Hits) >= limit {
				break
			}
		}
		out.Count = len(out.Hits)

		if out.Count == 0 {
			return textResult(fmt.Sprintf("没有与 %q 相关的 SKILL。", q)), out, nil
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, "共 %d 条命中:\n", out.Count)
		for _, h := range out.Hits {
			fmt.Fprintf(&sb, "- %s:%s(%s)\n", h.ID, h.Snippet, h.Path)
		}
		return textResult(strings.TrimRight(sb.String(), "\n")), out, nil
	}
}

// matchSkill 在 name/description/正文里找关键词,返回片段与是否命中。
// 正文按需加载(目录来源内存里有,库来源读库内文件)。
func matchSkill(d Deps, sk model.Skill, lowerQuery string) (string, bool) {
	if strings.Contains(strings.ToLower(sk.Name), lowerQuery) {
		return "命中 name: " + sk.Name, true
	}
	if strings.Contains(strings.ToLower(sk.Description), lowerQuery) {
		return "命中 description: " + truncateRunes(sk.Description, 160), true
	}

	body := d.skillBody(sk)
	if body == "" {
		return "", false
	}
	idx := strings.Index(strings.ToLower(body), lowerQuery)
	if idx < 0 {
		return "", false
	}
	// 取命中位置前后的窗口,做单行片段。
	const window = 60
	start := idx - window
	if start < 0 {
		start = 0
	}
	stop := idx + len(lowerQuery) + window
	if stop > len(body) {
		stop = len(body)
	}
	snippet := strings.Join(strings.Fields(body[start:stop]), " ")
	return "命中正文: …" + truncateRunes(snippet, 160) + "…", true
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ---------------- bb_skill_read ----------------

type skillReadIn struct {
	ID     string `json:"id" jsonschema:"SKILL 的 id(bb_skill_list 可查)"`
	Offset int    `json:"offset,omitempty" jsonschema:"从第几行开始读(0 起),默认 0"`
	Limit  int    `json:"limit,omitempty" jsonschema:"最多读多少行;留空或 0 表示读到结尾"`
}

type skillReadOut struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Offset     int      `json:"offset"`
	Limit      int      `json:"limit"`
	TotalLines int      `json:"totalLines"`
	Lines      []string `json:"lines"`
	Body       string   `json:"body"`
}

func skillReadTool(d Deps) Handler[skillReadIn, skillReadOut] {
	return func(ctx context.Context, in skillReadIn) (*CallToolResult, skillReadOut, error) {
		out := skillReadOut{ID: in.ID, Lines: []string{}}

		sk, body, ok := d.loadSkillBody(in.ID)
		if !ok {
			return failWith[skillReadOut](out, "not_found",
				"找不到 id 为 "+in.ID+" 的 SKILL",
				"先 bb_skill_list 查看可用 id;若是磁盘上的 skill,先 bb_scan 扫一遍")
		}
		out.Name = sk.Name
		out.Path = sk.Path

		lines := strings.Split(body, "\n")
		out.TotalLines = len(lines)

		offset := in.Offset
		if offset < 0 {
			offset = 0
		}
		if offset > len(lines) {
			offset = len(lines)
		}
		stop := len(lines)
		if in.Limit > 0 && offset+in.Limit < stop {
			stop = offset + in.Limit
		}

		out.Offset = offset
		out.Limit = in.Limit
		out.Lines = append(out.Lines, lines[offset:stop]...)
		out.Body = strings.Join(out.Lines, "\n")

		var sb strings.Builder
		fmt.Fprintf(&sb, "%s(%s)第 %d-%d 行,共 %d 行\n", sk.ID, sk.Path, offset+1, stop, out.TotalLines)
		sb.WriteString(out.Body)
		return textResult(sb.String()), out, nil
	}
}

// ---------------- bb_validate ----------------

type validateIn struct {
	ID string `json:"id,omitempty" jsonschema:"只校验这个 id;留空校验全部"`
}

type validateItem struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Path       string        `json:"path"`
	IssueCount int           `json:"issueCount"`
	HasError   bool          `json:"hasError"`
	Issues     []model.Issue `json:"issues"`
}

type validateOut struct {
	Count      int            `json:"count"`
	ErrorItems int            `json:"errorItems"`
	WarnItems  int            `json:"warnItems"`
	Items      []validateItem `json:"items"`
}

func validateTool(d Deps) Handler[validateIn, validateOut] {
	return func(ctx context.Context, in validateIn) (*CallToolResult, validateOut, error) {
		prefix := strings.TrimSpace(in.ID)
		skills, err := d.mergeSkills(prefix)
		if err != nil {
			return failWith[validateOut](validateOut{Items: []validateItem{}},
				"library_unreadable", "库文件读取失败: "+err.Error(), "检查 library.json 是否为合法 JSON")
		}
		if len(skills) == 0 {
			if prefix != "" {
				return failWith[validateOut](validateOut{Items: []validateItem{}},
					"not_found", "找不到 id 为 "+prefix+" 的 SKILL", "先 bb_skill_list 查看可用 id")
			}
			return textResult("没有可校验的 SKILL。先用 bb_scan 扫目录或 bb_import 导入。"),
				validateOut{Items: []validateItem{}}, nil
		}

		out := validateOut{Items: []validateItem{}}
		for _, sk := range skills {
			item := validateItem{ID: sk.ID, Name: sk.Name, Path: sk.Path, Issues: []model.Issue{}}

			// 优先重新从磁盘解析,拿到最新 issue(文件可能已被编辑)。
			if sk.Path != "" {
				if fresh, perr := skillmd.ParseFile(sk.Path, sk.Root, sk.ID); perr == nil {
					item.Name = firstNonEmptyStr(fresh.Name, sk.Name)
					item.Issues = nonNilIssues(fresh.Issues)
				} else {
					item.Issues = nonNilIssues(sk.Issues)
				}
			} else {
				item.Issues = nonNilIssues(sk.Issues)
			}

			item.IssueCount = len(item.Issues)
			item.HasError = model.IsErrorLevel(item.Issues)
			if item.HasError {
				out.ErrorItems++
			} else if item.IssueCount > 0 {
				out.WarnItems++
			}
			out.Items = append(out.Items, item)
		}
		out.Count = len(out.Items)

		var sb strings.Builder
		fmt.Fprintf(&sb, "校验 %d 个 SKILL:有 error 的 %d 个,仅有 warn/info 的 %d 个", out.Count, out.ErrorItems, out.WarnItems)
		for _, item := range out.Items {
			if item.IssueCount == 0 {
				fmt.Fprintf(&sb, "\n- %s: 通过", item.ID)
				continue
			}
			fmt.Fprintf(&sb, "\n- %s:", item.ID)
			for _, it := range item.Issues {
				fmt.Fprintf(&sb, "\n  [%s] %s: %s", it.Level, it.Code, it.Message)
				if it.Hint != "" {
					sb.WriteString("(提示:" + it.Hint + ")")
				}
			}
		}
		return textResult(sb.String()), out, nil
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---------------- bb_import ----------------

type importIn struct {
	Path    string `json:"path" jsonschema:"要导入的路径:mcp.json 文件或 skill 目录(绝对路径)"`
	Kind    string `json:"kind,omitempty" jsonschema:"auto|mcp|skill,默认 auto(按 path 形态判断)"`
	Confirm *bool  `json:"confirm,omitempty" jsonschema:"必须显式传 true 才会写库"`
}

type importOut struct {
	Path    string        `json:"path"`
	Kind    string        `json:"kind"`
	Added   int           `json:"added"`
	Updated int           `json:"updated"`
	Issues  []model.Issue `json:"issues"`
}

func importTool(d Deps) Handler[importIn, importOut] {
	return func(ctx context.Context, in importIn) (*CallToolResult, importOut, error) {
		out := importOut{Path: in.Path, Issues: []model.Issue{}}

		if in.Confirm == nil || !*in.Confirm {
			return failWith[importOut](out, "confirm_required",
				"导入会写入自建库,需要 confirm=true",
				"导入会覆盖同 id 的已有条目(旧库先备份为 *.bak-<时间戳>);确认后带 confirm:true 重试")
		}
		if d.Store == nil {
			return failWith[importOut](out, "no_store", "当前没有可用的库(未装配 Store)", "用 -data 指定数据目录后重启")
		}

		path := strings.TrimSpace(in.Path)
		if path == "" {
			return failWith[importOut](out, "bad_request", "path 不能为空", "传 mcp.json 或 skill 目录的绝对路径")
		}

		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		if kind == "" || kind == "auto" {
			kind = "skill"
			if strings.HasSuffix(strings.ToLower(path), ".json") {
				kind = "mcp"
			}
		}
		out.Kind = kind

		var res store.ImportResult
		var err error
		switch kind {
		case "mcp":
			res, err = d.Store.ImportMCPServersFromFile(path)
		case "skill":
			res, err = d.Store.ImportSkillsFromDir(path)
		default:
			return failWith[importOut](out, "bad_request", "未知的 kind: "+in.Kind,
				"kind 只能是 auto / mcp / skill")
		}

		out.Added = res.Added
		out.Updated = res.Updated
		out.Issues = nonNilIssues(res.Issues)
		if err != nil {
			return failWith[importOut](out, "import_failed", err.Error(),
				"检查路径是否存在、是否可读;mcp.json 需是合法 JSON")
		}

		var sb strings.Builder
		fmt.Fprintf(&sb, "已导入 %s(%s):新增 %d 条,更新 %d 条,库 %s",
			path, kind, out.Added, out.Updated, d.Store.Path())
		if len(out.Issues) > 0 {
			fmt.Fprintf(&sb, "\n有 %d 条 issue:", len(out.Issues))
			for _, it := range out.Issues {
				fmt.Fprintf(&sb, "\n- [%s] %s: %s", it.Level, it.Code, it.Message)
			}
		}
		return textResult(sb.String()), out, nil
	}
}

// ---------------- bb_export ----------------

type exportIn struct {
	Kind string `json:"kind" jsonschema:"导出形态:mcp(导出整库为 mcp.json)或 skill(导出单个 SKILL 目录)"`
	// 注意:jsonschema tag 的文本里不能出现 "WORD=" 形式(如 kind=mcp),
	// 否则 jsonschema-go 会把它当成属性语法而解析失败,WithInputSchema 静默丢弃 schema。
	ID      string `json:"id,omitempty" jsonschema:"导出 skill 形态时必填:要导出的 SKILL id(bb_skill_list 可查)"`
	Dest    string `json:"dest" jsonschema:"目标路径:mcp 形态填 mcp.json 的完整文件路径;skill 形态填 skill 集合的父目录"`
	Confirm *bool  `json:"confirm,omitempty" jsonschema:"必须显式传 true 才会写盘"`
}

type exportOut struct {
	Kind    string   `json:"kind"`
	Count   int      `json:"count"`
	Paths   []string `json:"paths"`
	Backups []string `json:"backups"`
}

func exportTool(d Deps) Handler[exportIn, exportOut] {
	return func(ctx context.Context, in exportIn) (*CallToolResult, exportOut, error) {
		out := exportOut{Kind: in.Kind, Paths: []string{}, Backups: []string{}}

		if in.Confirm == nil || !*in.Confirm {
			return failWith[exportOut](out, "confirm_required",
				"导出会写盘,需要 confirm=true",
				"目标文件已存在时会先备份为 *.bak-<时间戳>;确认后带 confirm:true 重试")
		}
		if d.Store == nil {
			return failWith[exportOut](out, "no_store", "当前没有可用的库(未装配 Store)", "用 -data 指定数据目录后重启")
		}
		dest := strings.TrimSpace(in.Dest)
		if dest == "" {
			return failWith[exportOut](out, "bad_request", "dest 不能为空",
				"kind=mcp 传 mcp.json 路径;kind=skill 传 skill 集合的父目录")
		}

		switch strings.ToLower(strings.TrimSpace(in.Kind)) {
		case "mcp":
			n, err := d.Store.ExportMCPFile(dest)
			out.Count = n
			out.Paths = append(out.Paths, dest)
			if err != nil {
				return failWith[exportOut](out, "export_failed", err.Error(),
					"检查目标目录是否可写;库是否为空")
			}
			return textResult(fmt.Sprintf("已导出 %d 个 MCP 到 %s", n, dest)), out, nil

		case "skill":
			if strings.TrimSpace(in.ID) == "" {
				return failWith[exportOut](out, "bad_request", "kind=skill 时 id 必填",
					"先用 bb_skill_list 查看库里的 skill id")
			}
			path, err := d.Store.ExportSkill(in.ID, dest)
			out.Count = 1
			out.Paths = append(out.Paths, path)
			if err != nil {
				return failWith[exportOut](out, "export_failed", err.Error(),
					"确认该 id 在库里存在;目标目录可写")
			}
			return textResult(fmt.Sprintf("已导出 SKILL %s 到 %s", in.ID, path)), out, nil

		default:
			return failWith[exportOut](out, "bad_request", "未知的 kind: "+in.Kind,
				"kind 只能是 mcp / skill")
		}
	}
}
