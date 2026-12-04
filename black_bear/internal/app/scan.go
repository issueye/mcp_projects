package app

import (
	"fmt"

	"blackbear/internal/config"
	"blackbear/internal/model"
	"blackbear/internal/scan"
)

// scanAll 按配置扫一遍 mcp.json 与 skill 根目录。
//
// 刻意不复用 main.go 里的同名逻辑:那里是给 MCP server 进程用的、错误只打 stderr;
// 这里要给 UI 一个"哪些文件没找到"的完整视图,所以把缺失路径也当成结果返回。
//
// 单个文件坏掉不该让整次刷新失败 —— 与 main.go 的处理一致:跳过并汇总。
func scanAll(cfg config.Config) ([]model.MCPServer, []model.Skill, error) {
	var servers []model.MCPServer
	seen := make(map[string]struct{})

	for _, path := range cfg.MCPFiles {
		list, _, err := scan.ParseMCPFile(path)
		if err != nil {
			// 缺失或坏文件:跳过,不中断整次扫描(UI 会在设置页展示缺失清单)。
			continue
		}
		for _, s := range list {
			key := path + "\x00" + s.ID
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			servers = append(servers, s)
		}
	}

	var skills []model.Skill
	for _, root := range cfg.SkillRoots {
		list, err := scan.ScanSkillRoot(root, cfg.MaxScanDepth)
		if err != nil {
			continue
		}
		skills = append(skills, list...)
	}
	for _, root := range cfg.SearchRoots {
		list, err := scan.ScanSkillRoot(root, cfg.MaxScanDepth)
		if err != nil {
			continue
		}
		skills = append(skills, list...)
	}

	if len(servers) == 0 && len(skills) == 0 {
		// 不是错误,只是空:把缺的路径告诉用户,便于他填设置页。
		missing := config.MissingMCPFiles(cfg)
		if len(missing) > 0 {
			return nil, nil, fmt.Errorf("没有扫描到任何条目;%d 个 mcp 文件不存在(首个: %s)", len(missing), missing[0])
		}
	}
	return servers, skills, nil
}
