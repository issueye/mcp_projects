// black_bear 是本机 MCP server 与 Agent SKILL 的集中管理台。
//
// 用法:
//
//	black-bear              打开桌面管理台(也可写 gui)
//	black-bear mcp          以 stdio MCP server 运行(无窗口)
//	black-bear version      打印版本与数据目录
//	black-bear -data <dir>  覆盖数据目录
//
// -data 写在子命令前后都行(black-bear mcp -data <dir>)。
// 数据目录优先级:-data 参数 > 环境变量 BLACK_BEAR_DATA > <UserHome>/.adago/black_bear。
package main

import (
	"flag"
	"fmt"
	"os"

	"blackbear/internal/app"
	"blackbear/internal/config"
	"blackbear/internal/mcp"
	"blackbear/internal/scan"
	"blackbear/internal/store"
)

// main 的返回码即进程退出码:0 正常,1 运行失败,2 用法错误。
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
	// flag 包遇到第一个非选项参数就停。子命令后面还带着参数的话再解析一遍:
	// 否则 `black-bear mcp -data X` 会静默忽略 -data,让服务悄悄用错数据目录。
	if rest := fs.Args(); len(rest) > 1 {
		if err := fs.Parse(rest[1:]); err != nil {
			return 2
		}
	}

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

// loadDeps 走一遍"加载配置 → 开库 → 扫描",装出 MCP server 与管理台共用的依赖。
//
// 扫描出的路径级问题打进 stderr:stdio 模式下它是唯一不破坏协议的出口。
// 管理台窗口看不到 stderr,但同样的问题会随 Deps.ScanProblems 带进界面。
func loadDeps(dir string) (mcp.Deps, error) {
	cfg, err := config.Load(dir)
	if err != nil {
		return mcp.Deps{}, fmt.Errorf("加载配置失败: %w", err)
	}
	cfg.Normalize()

	st, err := store.Open(dir)
	if err != nil {
		return mcp.Deps{}, fmt.Errorf("打开库失败: %w", err)
	}

	res := scan.Run(*cfg)
	for _, p := range res.Problems {
		if p.Missing {
			continue // 缺省候选里本来就有不存在的,不算问题
		}
		fmt.Fprintf(os.Stderr, "扫描 %s 有问题", p.Path)
		if p.Message != "" {
			fmt.Fprintf(os.Stderr, ":%s\n", p.Message)
		} else {
			fmt.Fprint(os.Stderr, "\n")
		}
		for _, it := range p.Issues {
			fmt.Fprintf(os.Stderr, "  [%s] %s: %s\n", it.Level, it.Code, it.Message)
		}
	}

	return mcp.Deps{
		Cfg:          cfg,
		DataDir:      dir,
		Store:        st,
		Scanned:      res.Servers,
		Skills:       res.Skills,
		ScanProblems: res.Problems,
	}, nil
}

// runMCP 启动 stdio MCP server。
//
// 注意:stdout 是 JSON-RPC 通道,本函数与 mcp 包内都不能往 stdout 打印任何文本;
// 所有日志/诊断必须走 stderr(os.Stderr),否则客户端会解析失败。
func runMCP(dir string) int {
	deps, err := loadDeps(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	fmt.Fprintf(os.Stderr, "black_bear %s mcp: 数据目录 %s,扫描到 %d 个 MCP / %d 个 SKILL\n",
		mcp.ServerVersion, dir, len(deps.Scanned), len(deps.Skills))

	if err := mcp.RunStdio(deps); err != nil {
		fmt.Fprintln(os.Stderr, "MCP 运行结束(错误):", err)
		return 1
	}
	return 0
}

// runGUI 打开桌面管理台。
//
// 与 runMCP 共用同一套依赖装配。GUI 模式同样不许往 stdout 打日志(窗口进程的
// stdout 无用且可能被管道接管),一律走 stderr。
func runGUI(dir string) int {
	deps, err := loadDeps(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := app.New(deps).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "管理台退出:", err)
		return 1
	}
	return 0
}

// runVersion 打印版本、数据目录与配置摘要,不弹窗。
//
// 纯只读:库句柄用 Attach 而不是 Open,不会顺手把数据目录建出来。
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
	fmt.Printf("探测超时: %ds  调用超时: %ds  扫描深度: %d  网关端口: %d\n",
		cfg.ProbeTimeoutSec, cfg.CallTimeoutSec, cfg.MaxScanDepth, cfg.GatewayPort)
	fmt.Printf("mcp 文件: %d 个  skill 根: %d 个  search 根: %d 个\n",
		len(cfg.MCPFiles), len(cfg.SkillRoots), len(cfg.SearchRoots))

	missing := config.MissingMCPFiles(*cfg)
	if len(missing) > 0 {
		fmt.Printf("未找到的 mcp 文件 %d 个:\n", len(missing))
		for _, p := range missing {
			fmt.Printf("  - %s\n", p)
		}
	}

	st, err := store.Attach(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打开库失败:", err)
		return 1
	}
	stats, err := st.Stats()
	if err != nil {
		// 库文件坏掉要说出来,别让"库:"这一行悄悄消失。
		fmt.Printf("库: 读取失败: %v\n", err)
		return 0
	}
	fmt.Printf("库: %d 个 MCP / %d 个 SKILL / %d 个备份\n",
		stats.MCPServers, stats.Skills, stats.Backups)
	return 0
}
