package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// backupShowLimit 是库页最多列出的备份条数(更多的留给人去看目录)。
const backupShowLimit = 12

// libraryPage 是自建库页:统计、导入、导出、备份。
//
// 所有写操作都走 app.go 里的 runAsync,按钮在 busy 时禁用;结果通过 Toast 汇报,
// 库统计随操作刷新 —— 不让"点了没反应"发生。
func (a *App) libraryPage(c *ui.Context, tk *theme.Tokens) {
	a.pageHeader(c, tk, "库", "自建库:<data>/library.json 与 <data>/skills/<id>/SKILL.md;写前先备份。",
		lucide.Library())

	busy := a.busy != ""

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 16, 24, 16).Gap(16).Children(func() {
			// 统计
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				display.Tag(c, fmt.Sprintf("%d MCP", a.libStats.MCPServers), display.TagProps{
					Size: theme.Middle, Variant: display.TagOutlined, Color: display.TagInfo, Icon: lucide.Plug(),
				})
				display.Tag(c, fmt.Sprintf("%d SKILL", a.libStats.Skills), display.TagProps{
					Size: theme.Middle, Variant: display.TagOutlined, Color: display.TagInfo, Icon: lucide.BookOpen(),
				})
				display.Tag(c, fmt.Sprintf("%d 备份", a.libStats.Backups), display.TagProps{
					Size: theme.Middle, Variant: display.TagOutlined, Color: display.TagWarning,
				})
				ui.Row(c).Grow(1)
				refresh := action.Button(c, "刷新", action.ButtonProps{Size: theme.Small})
				if refresh.Clicked() {
					a.refreshLibrary()
				}
			})

			layout.Divider(c, layout.DividerProps{})

			// 导入 mcp.json
			a.section(c, "导入 mcp.json",
				"按 id 合并进库:库里没有则新增,已有则覆盖(旧库先备份)。")
			ui.Row(c).Gap(8).Children(func() {
				field.Input(c, &a.libMCPPath, field.InputProps{
					Size: theme.Small, Placeholder: `C:\Users\you\.adago\mcp.json`,
				}).Grow(1)
				btn := action.Button(c, "导入", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				if busy {
					btn.Disabled(true)
				}
				if btn.Clicked() {
					a.importMCPFile(a.libMCPPath)
				}
			})

			// 导入 skill 目录
			a.section(c, "导入 skill 目录",
				"递归扫描该目录(深度取 settings 的 maxScanDepth),把每个 SKILL.md 的全文复制进库。")
			ui.Row(c).Gap(8).Children(func() {
				field.Input(c, &a.libSkillDir, field.InputProps{
					Size: theme.Small, Placeholder: `C:\Users\you\.agents\skills`,
				}).Grow(1)
				btn := action.Button(c, "导入", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				if busy {
					btn.Disabled(true)
				}
				if btn.Clicked() {
					a.importSkillDir(a.libSkillDir)
				}
			})

			layout.Divider(c, layout.DividerProps{})

			// 导出整库为 mcp.json
			a.section(c, "导出整库为 mcp.json",
				"生成 {\"version\":1,\"servers\":[...]};目标已存在时先备份为 *.bak-<时间戳>。")
			ui.Row(c).Gap(8).Children(func() {
				field.Input(c, &a.libExportPath, field.InputProps{
					Size: theme.Small, Placeholder: `C:\Users\you\.adago\mcp.json`,
				}).Grow(1)
				btn := action.Button(c, "导出", action.ButtonProps{Size: theme.Small})
				if busy {
					btn.Disabled(true)
				}
				if btn.Clicked() {
					a.exportMCPFile(a.libExportPath)
				}
			})

			// 导出单个 skill
			a.section(c, "导出 SKILL",
				"写到 <目标父目录>/<id>/SKILL.md;目标已存在时先备份。")
			ui.Row(c).Gap(8).Children(func() {
				if len(a.libSkills) == 0 {
					display.Text(c, "库里的 SKILL 为空,先导入。", display.TextProps{
						FontSize: 11, Type: display.TextSecondary,
					})
				} else {
					opts := make([]field.SelectOption, 0, len(a.libSkills))
					for _, sk := range a.libSkills {
						opts = append(opts, field.SelectOption{Value: sk.ID, Label: sk.ID})
					}
					field.Select(c, &a.libExportID, field.SelectProps{
						Options: opts, Placeholder: "选择 SKILL", Size: theme.Small, Variant: field.InputOutlined,
					})
					field.Input(c, &a.libExportRoot, field.InputProps{
						Size: theme.Small, Placeholder: "目标父目录",
					}).Grow(1)
					btn := action.Button(c, "导出", action.ButtonProps{Size: theme.Small})
					if busy {
						btn.Disabled(true)
					}
					if btn.Clicked() {
						a.exportSkill(a.libExportID, a.libExportRoot)
					}
				}
			})

			layout.Divider(c, layout.DividerProps{})

			// 备份清单
			a.section(c, "备份", "所有写操作前的旧文件副本,按时间倒序;超过 12 条只显示最新的。")
			if len(a.libBackups) == 0 {
				display.Text(c, "还没有备份文件。", display.TextProps{FontSize: 11, Type: display.TextSecondary})
				return
			}
			shown := a.libBackups
			if len(shown) > backupShowLimit {
				shown = shown[:backupShowLimit]
			}
			for _, b := range shown {
				b := b
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					display.Text(c, unixLabel(b.ModifiedUnix), display.TextProps{
						FontSize: 10, Type: display.TextSecondary, Rows: 1,
					})
					display.Text(c, clip(b.Path, 80), display.TextProps{
						FontSize: 10, Code: true, Rows: 1,
					}).Grow(1)
					display.Text(c, fmt.Sprintf("%d B", b.Size), display.TextProps{
						FontSize: 10, Type: display.TextSecondary, Rows: 1,
					})
				})
			}
			if len(a.libBackups) > backupShowLimit {
				display.Text(c, fmt.Sprintf("…另有 %d 条更早的备份未列出", len(a.libBackups)-backupShowLimit),
					display.TextProps{FontSize: 10, Type: display.TextSecondary})
			}
		})
	})
	area.Grow(1).FillWidth()
}

// section 是库页/设置页的小节标题 + 一句说明。
func (a *App) section(c *ui.Context, title, desc string) {
	ui.Column(c).Gap(2).Children(func() {
		display.Text(c, title, display.TextProps{Strong: true, FontSize: 12})
		display.Text(c, desc, display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
	})
}
