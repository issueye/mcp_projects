package app

// 本文件是库页的"库内容"卡片：把 library.json 里实际有什么列出来。
//
// 之前库页只有统计/导入/导出/备份，用户看不到库里的条目，也就没法在库页
// 上编辑或移除它们。这里按 MCP、SKILL 两段列出库条目；右键菜单与 MCP / SKILL
// 两个页面的行菜单是同一套（a.mcpMenu / a.skillMenu），点行则跳到对应页面。

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// libraryContentCard 画库里的 MCP 与 SKILL 列表。
func (a *App) libraryContentCard(c *ui.Context, tk *theme.Tokens) {
	a.card(c, tk, lucide.Database(), "库内容",
		"library.json 里实际存在的条目；右键可编辑信息、导出或移除。",
		func() {
			if len(a.libMCPs) == 0 && len(a.libSkills) == 0 {
				display.Text(c, "库里还没有条目。用下面的「导入」卡片或右键菜单导入 mcp.json / skill 目录。",
					display.TextProps{FontSize: 11, Type: display.TextSecondary, Rows: 2})
				return
			}

			if len(a.libMCPs) > 0 {
				display.Text(c, fmt.Sprintf("MCP 服务 · %d", len(a.libMCPs)),
					display.TextProps{FontSize: 10, Type: display.TextSecondary})
				rows := make([]rowSpec, 0, len(a.libMCPs))
				for _, s := range a.libMCPs {
					rows = append(rows, rowSpec{
						Key:         "lib-mcp:" + s.ID,
						Label:       s.ID,
						Description: s.Transport + " · " + clipPath(endpoint(s), 72),
						Icon:        transportIcon(s),
						Extra:       enabledLabel(s),
						Menu:        a.mcpMenu(s),
					})
				}
				if clicked := a.listView(c, tk, rows, ""); clicked != "" {
					// Key 带前缀，取回真正 id。
					id := trimLibKey(clicked, "lib-mcp:")
					if _, ok := a.findMCP(id); ok {
						a.activePage = pageMCP
						a.selectedMCP = id
						a.detailOpen = true
					}
				}
			}

			if len(a.libSkills) > 0 {
				ui.Column(c).Margin(10, 0, 0, 0).Children(func() {
					display.Text(c, fmt.Sprintf("SKILL · %d", len(a.libSkills)),
						display.TextProps{FontSize: 10, Type: display.TextSecondary})
					rows := make([]rowSpec, 0, len(a.libSkills))
					for _, s := range a.libSkills {
						name := s.Name
						if name == "" {
							name = s.ID
						}
						rows = append(rows, rowSpec{
							Key:         "lib-skill:" + s.ID,
							Label:       name,
							Description: clip(s.Description, 80),
							Icon:        lucide.BookOpen(),
							Menu:        a.skillMenu(s),
						})
					}
					if clicked := a.listView(c, tk, rows, ""); clicked != "" {
						id := trimLibKey(clicked, "lib-skill:")
						if _, ok := a.findSkill(id); ok {
							a.activePage = pageSkill
							a.selectedSk = id
							a.detailOpen = true
						}
					}
				})
			}

			display.Text(c, "库条目是配置组成员的唯一来源；移除库条目会同时从配置组里摘掉该 id。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
		})
}

// trimLibKey 去掉库页列表行的前缀，还原成条目 id。
func trimLibKey(key, prefix string) string {
	if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
		return key[len(prefix):]
	}
	return key
}
