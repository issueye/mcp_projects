package app

// 本文件把自建库里的条目并进 MCP / SKILL 两个页面的列表。
//
// 页面原本只显示"扫描到的文件":导入进库的条目在 library.json 里，不在 mcp.json 或
// skillRoots 里，于是导入了却看不到。这里按 id 合并（文件优先）：文件来源排前面，
// 库里独有的补在后面，并标上 SourceKind=library 以便详情隐藏"导入到库"。

import (
	"strings"

	"blackbear/internal/model"
)

// mergeLibrary 用库里的 MCP / SKILL 补齐当前快照。
func (a *App) mergeLibrary() {
	if a.deps.Store == nil {
		return
	}
	if lib, err := a.deps.Store.ListMCPServers(""); err == nil {
		a.servers = mergeServers(a.servers, lib)
	}
	if lib, err := a.deps.Store.ListSkills(""); err == nil {
		a.skills = mergeSkills(a.skills, lib)
	}
}

// mergeServers 把库里独有的 MCP 补进列表（同 id 以文件来源为准）。
func mergeServers(file, lib []model.MCPServer) []model.MCPServer {
	out := append([]model.MCPServer(nil), file...)
	seen := make(map[string]struct{}, len(out))
	for _, s := range out {
		seen[strings.ToLower(s.ID)] = struct{}{}
	}
	for _, s := range lib {
		key := strings.ToLower(s.ID)
		if _, dup := seen[key]; dup {
			continue
		}
		s.SourceFile = ""
		s.SourceKind = model.SourceKindLibrary
		out = append(out, s)
		seen[key] = struct{}{}
	}
	return out
}

// mergeSkills 把库里独有的 SKILL 补进列表（同 id 以扫描到的文件为准）。
func mergeSkills(scanned, lib []model.Skill) []model.Skill {
	out := append([]model.Skill(nil), scanned...)
	seen := make(map[string]struct{}, len(out))
	for _, s := range out {
		seen[strings.ToLower(s.ID)] = struct{}{}
	}
	for _, s := range lib {
		key := strings.ToLower(s.ID)
		if _, dup := seen[key]; dup {
			continue
		}
		s.SourceKind = model.SourceKindLibrary
		out = append(out, s)
		seen[key] = struct{}{}
	}
	return out
}
