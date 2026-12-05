package scan

// 本文件是「按配置全量扫描」的入口：管理台与 MCP server 进程共用同一份，
// 两边对"哪些路径出过问题"的理解因此一致，不会各写一套循环然后漂移。

import (
	"errors"
	"os"
	"path/filepath"

	"blackbear/internal/config"
	"blackbear/internal/model"
)

// 路径种类（Problem.Kind）。
const (
	KindMCP   = "mcp"
	KindSkill = "skill"
)

// Result 是一次全量扫描的产出。
type Result struct {
	// Servers 是各 mcpFiles 里解析出的 server（带来源文件）。
	Servers []model.MCPServer
	// Skills 是各 skillRoots / searchRoots 下扫到的 SKILL。
	Skills []model.Skill
	// Problems 汇总"配置里有、实际没能用上"的路径及原因。
	Problems []Problem
}

// Problem 是配置里某个路径出的问题。
//
// 路径不存在（Missing）不算错误：缺省候选里本来就有不存在的，设置页单独列它们。
// 其余情况——文件读不到、JSON 坏、根目录不是目录、文件里有条目被跳过——
// 都意味着用户配置的东西没有生效，必须让人看见，不许静默跳过。
type Problem struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"` // "mcp" | "skill"
	Missing bool   `json:"missing,omitempty"`
	// Message 是整个路径级的原因（坏 JSON、不是目录……）；有条目被跳过时为空，见 Issues。
	Message string        `json:"message,omitempty"`
	Issues  []model.Issue `json:"issues,omitempty"`
}

// Run 按配置把 mcpFiles 与 skillRoots / searchRoots 扫一遍。
//
// 单个路径出问题不中断整次扫描，问题记进 Problems：调用方要么把它显示出来，
// 要么打进日志，但不能丢掉——列表悄悄少几项是最难被发现的那种故障。
func Run(cfg config.Config) Result {
	var res Result

	for _, path := range cfg.MCPFiles {
		if p, bad := statProblem(path, KindMCP); bad {
			res.Problems = append(res.Problems, p)
			continue
		}
		servers, issues, err := ParseMCPFile(path)
		p := Problem{Path: filepath.Clean(path), Kind: KindMCP}
		switch {
		case err != nil:
			p.Message = err.Error()
		case len(issues) > 0:
			p.Issues = issues // 条目被跳过（缺 id、transport 非法……），文件本身还能用
		}
		if p.Message != "" || len(p.Issues) > 0 {
			res.Problems = append(res.Problems, p)
		}
		res.Servers = append(res.Servers, servers...)
	}

	roots := make([]string, 0, len(cfg.SkillRoots)+len(cfg.SearchRoots))
	roots = append(roots, cfg.SkillRoots...)
	roots = append(roots, cfg.SearchRoots...)
	for _, root := range roots {
		if p, bad := statProblem(root, KindSkill); bad {
			res.Problems = append(res.Problems, p)
			continue
		}
		skills, err := ScanSkillRoot(root, cfg.MaxScanDepth)
		if err != nil {
			res.Problems = append(res.Problems, Problem{Path: filepath.Clean(root), Kind: KindSkill, Message: err.Error()})
			continue
		}
		res.Skills = append(res.Skills, skills...)
	}

	return res
}

// statProblem 先看路径本身能不能用：不存在，或 Stat 就失败时返回带原因的 Problem。
func statProblem(path, kind string) (Problem, bool) {
	p := Problem{Path: filepath.Clean(path), Kind: kind}
	_, err := os.Stat(path)
	switch {
	case err == nil:
		return p, false
	case errors.Is(err, os.ErrNotExist):
		p.Missing = true
	default:
		p.Message = err.Error()
	}
	return p, true
}
