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
		lucide.Library(), func() {
			refresh := action.ActionIcon(c, lucide.RotateCw(), action.ActionIconProps{
				Variant:   action.ActionIconBorderless,
				BlockSize: 30,
				GlyphSize: 14,
				Title:     "刷新库统计",
			})
			if refresh.Clicked() {
				a.refreshLibrary()
			}
		})

	busy := a.busy != ""

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(16, 16, 24, 16).Gap(14).Children(func() {
			// 统计
			ui.Row(c).Gap(8).AlignItems(ui.Stretch).Children(func() {
				a.statCard(c, tk, "MCP 服务", a.libStats.MCPServers, lucide.Plug())
				a.statCard(c, tk, "SKILL", a.libStats.Skills, lucide.BookOpen())
				a.statCard(c, tk, "备份", a.libStats.Backups, lucide.History())
			})

			// 库内容：库里的 MCP / SKILL，右键编辑或移除。
			a.libraryContentCard(c, tk)

			// 导入
			a.card(c, tk, lucide.Upload(), "导入",
				"按 id 合并进库:库里没有则新增,已有则覆盖(旧库先备份)。", func() {
					ui.Column(c).Gap(10).Children(func() {
						a.inputRow(c, "导入 mcp.json", &a.libMCPPath,
							`C:\Users\you\.adago\mcp.json`, "导入", true, busy, a.importMCPFile)
						a.inputRow(c, "导入 skill 目录", &a.libSkillDir,
							`C:\Users\you\.agents\skills`, "导入", true, busy, a.importSkillDir)
					})
				})

			// 导出
			a.card(c, tk, lucide.Download(), "导出",
				"整库导出为 mcp.json;单个 SKILL 写到 <目标父目录>/<id>/SKILL.md。目标已存在时先备份。", func() {
					ui.Column(c).Gap(10).Children(func() {
						a.inputRow(c, "目标 mcp.json 路径", &a.libExportPath,
							`C:\Users\you\.adago\mcp.json`, "导出", false, busy, a.exportMCPFile)
						if len(a.libSkills) == 0 {
							display.Text(c, "库里的 SKILL 为空,先导入。", display.TextProps{
								FontSize: 11, Type: display.TextSecondary,
							})
						} else {
							ui.Column(c).Gap(4).Children(func() {
								display.Text(c, "导出单个 SKILL", display.TextProps{FontSize: 10, Type: display.TextSecondary})
								ui.Row(c).Gap(8).Children(func() {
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
								})
							})
						}
					})
				})

			// 备份
			a.card(c, tk, lucide.History(), "备份",
				"所有写操作前的旧文件副本,按时间倒序;超过 12 条只显示最新的。", func() {
					ui.Column(c).Gap(6).Children(func() {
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
							ui.Row(c).Gap(10).AlignItems(ui.Center).ContextMenu(a.backupMenu(b)).Children(func() {
								display.Text(c, unixLabel(b.ModifiedUnix), display.TextProps{
									FontSize: 10, Type: display.TextSecondary, Rows: 1,
								})
								display.Text(c, clip(b.Path, 96), display.TextProps{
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
		})
	})
	area.Grow(1).FillWidth()
}

// statCard 是库页顶部的统计块:大数字 + 名称 + 图标。三块等分整行宽度。
//
// 用描边而不是灰底填充:黑白设计里靠发丝线与字重分层,不靠色块。
func (a *App) statCard(c *ui.Context, tk *theme.Tokens, label string, n int, icon *ui.SVG) {
	block := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).Padding(10, 12).Grow(1)
	block.Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(1).Children(func() {
				display.Text(c, fmt.Sprintf("%d", n), display.TextProps{Strong: true, FontSize: 20})
				display.Text(c, label, display.TextProps{FontSize: 10, Type: display.TextSecondary})
			})
			ui.Row(c).Grow(1)
			ui.Icon(c, icon).FontSize(16).TextColor(tk.TextQuaternary)
		})
	})
}

// inputRow 是"小标题 + 输入框 + 右侧按钮"的一行,库页与设置页共用。
func (a *App) inputRow(c *ui.Context, label string, value *string, placeholder, btnLabel string, primary, disabled bool, onClick func(string)) {
	ui.Column(c).Gap(4).Children(func() {
		display.Text(c, label, display.TextProps{FontSize: 10, Type: display.TextSecondary})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			field.Input(c, value, field.InputProps{
				Size: theme.Small, Placeholder: placeholder,
			}).Grow(1)
			variant := action.Default
			if primary {
				variant = action.Primary
			}
			btn := action.Button(c, btnLabel, action.ButtonProps{Size: theme.Small, Variant: variant})
			if disabled {
				btn.Disabled(true)
			}
			if btn.Clicked() {
				onClick(*value)
			}
		})
	})
}

// card 是带边框的内容分组:图标 + 标题 + 说明 + 正文。
// 库页与设置页用它把"导入/导出/备份/扫描路径"分成可扫读的块。
func (a *App) card(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, desc string, body func()) {
	block := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).Padding(14)
	block.Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(tk.TextTertiary)
			ui.Column(c).Gap(1).Children(func() {
				display.Text(c, title, display.TextProps{Strong: true, FontSize: 12})
				if desc != "" {
					display.Text(c, desc, display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
				}
			})
		})
		ui.Column(c).Margin(10, 0, 0, 0).Children(body)
	})
}
