// black_bear 是本机 MCP server 与 Agent SKILL 的集中管理台。
//
// 用法:
//
//	black-bear              打开桌面管理台(也可写 gui)
//	black-bear mcp          以 stdio MCP server 运行(无窗口)
//	black-bear version      打印版本与数据目录
//	black-bear -data <dir>  覆盖数据目录
//
// 数据目录优先级:-data 参数 > 环境变量 BLACK_BEAR_DATA > <UserHome>/.adago/black_bear。
package main

import (
	"flag"
	"fmt"
	"os"

	"blackbear/internal/app"
	"blackbear/internal/config"
	"blackbear/internal/mcp"
	"blackbear/internal/model"
	"blackbear/internal/scan"
	"blackbear/internal/store"
)

// exitCode 是 main 的返回码,便于单测与延迟退出。
func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("black-bear", flag.ContinueOnError)
	// 解析失败时不要往 stdout 打 usage —— mcp 模式下 stdout 是协议通道。
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data", "", "覆盖数据目录(绝对路径);缺省用 $BLACK_BEAR_DATA 或 <UserHome>/.adago/black_bear")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	cmd := fs.Arg(0)

	dir, err := config.ResolveDataDir(*dataDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return 1
	}

	switch cmd {
	case "mcp":
		return runMCP(dir)
	case "version":
		return runVersion(dir)
	case "", "gui":
		return runGUI(dir)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n用法: black-bear [-data <dir>] [mcp|gui|version]\n", cmd)
		return 2
	}
}

// runMCP 启动 stdio MCP server。
//
// 注意:stdout 是 JSON-RPC 通道,本函数与 mcp 包内都不能往 stdout 打印任何文本;
// 所有日志/诊断必须走 stderr(os.Stderr),否则客户端会解析失败。
func runMCP(dir string) int {
	cfg, err := config.Load(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载配置失败:", err)
		return 1
	}
	cfg.Normalize()

	st, err := store.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开库失败:", err)
		return 1
	}

	scanned := scanMCPFiles(cfg)
	skills := scanSkillRoots(cfg)

	deps := mcp.Deps{
		Cfg:     cfg,
		DataDir: dir,
		Store:   st,
		Scanned: scanned,
		Skills:  skills,
	}

	fmt.Fprintf(os.Stderr, "black_bear %s mcp: 数据目录 %s,扫描到 %d 个 MCP / %d 个 SKILL\n",
		mcp.ServerVersion, dir, len(scanned), len(skills))

	if err := mcp.RunStdio(deps); err != nil {
		fmt.Fprintln(os.Stderr, "MCP 运行结束(错误):", err)
		return 1
	}
	return 0
}

// runGUI 打开桌面管理台。
//
// 与 runMCP 共用同一套"加载配置 → 开库 → 扫描"流程,只是最后交给 app 开窗口
// 而不是 RunStdio。GUI 模式同样不许往 stdout 打日志(窗口进程的 stdout 无用且
// 可能被管道接管),一律走 stderr。
func runGUI(dir string) int {
	cfg, err := config.Load(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载配置失败:", err)
		return 1
	}
	cfg.Normalize()

	st, err := store.Open(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开库失败:", err)
		return 1
	}

	deps := mcp.Deps{
		Cfg:     cfg,
		DataDir: dir,
		Store:   st,
		Scanned: scanMCPFiles(cfg),
		Skills:  scanSkillRoots(cfg),
	}

	if err := app.New(deps).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "管理台退出:", err)
		return 1
	}
	return 0
}

// scanMCPFiles 扫描配置里的 mcp.json。// 单个文件坏掉不该让整个 mcp 服务起不来:错误只打到 stderr,继续扫下一个。
func scanMCPFiles(cfg *config.Config) []model.MCPServer {
	var out []model.MCPServer
	seen := map[string]bool{}

	for _, path := range cfg.MCPFiles {
		servers, issues, err := scan.ParseMCPFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 mcp 文件 %s: %v\n", path, err)
			continue
		}
		for _, it := range issues {
			fmt.Fprintf(os.Stderr, "mcp 文件 %s: [%s] %s: %s\n", path, it.Level, it.Code, it.Message)
		}
		for _, s := range servers {
			key := path + "\x00" + s.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, s)
		}
	}
	return out
}

// scanSkillRoots 扫描配置里的 skill 根目录。
func scanSkillRoots(cfg *config.Config) []model.Skill {
	var out []model.Skill

	for _, root := range cfg.SkillRoots {
		skills, err := scan.ScanSkillRoot(root, cfg.MaxScanDepth)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 skill 根 %s: %v\n", root, err)
			continue
		}
		out = append(out, skills...)
	}
	// searchRoots 是"按需递归找 SKILL.md"的目录,同样扫进来(深度受 maxScanDepth 限制)。
	for _, root := range cfg.SearchRoots {
		skills, err := scan.ScanSkillRoot(root, cfg.MaxScanDepth)
		if err != nil {
			fmt.Fprintf(os.Stderr, "跳过 search 根 %s: %v\n", root, err)
			continue
		}
		out = append(out, skills...)
	}
	return out
}

// runVersion 打印版本、数据目录与配置摘要,不弹窗。
func runVersion(dir string) int {
	cfg, err := config.Load(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "加载配置失败:", err)
		return 1
	}
	cfg.Normalize()

	fmt.Printf("black-bear %s\n", mcp.ServerVersion)
	fmt.Printf("数据目录: %s\n", dir)
	fmt.Printf("配置文件: %s\n", config.Path(dir))
	fmt.Printf("探测超时: %ds  调用超时: %ds  扫描深度: %d\n",
		cfg.ProbeTimeoutSec, cfg.CallTimeoutSec, cfg.MaxScanDepth)
	fmt.Printf("mcp 文件: %d 个  skill 根: %d 个  search 根: %d 个\n",
		len(cfg.MCPFiles), len(cfg.SkillRoots), len(cfg.SearchRoots))

	missing := config.MissingMCPFiles(*cfg)
	if len(missing) > 0 {
		fmt.Printf("未找到的 mcp 文件 %d 个:\n", len(missing))
		for _, p := range missing {
			fmt.Printf("  - %s\n", p)
		}
	}

	if st, err := store.Open(dir); err == nil {
		if stats, err := st.Stats(); err == nil {
			fmt.Printf("库: %d 个 MCP / %d 个 SKILL / %d 个备份\n",
				stats.MCPServers, stats.Skills, stats.Backups)
		}
	}
	return 0
}
