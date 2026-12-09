package app

// 本文件是四个页面的右键菜单：MCP / SKILL / 库 / 配置组。
//
// 每个菜单都在"这一行"上取到条目快照，菜单项只改状态或调已有的动作函数；
// 剪贴板不在这里直接写（菜单回调里没有可信的 *ui.Context），改成记一条
// copyPending，由 view 每帧开头的 flushCopy 写剪贴板并弹 Toast。

import (
	"fmt"

	"blackbear/internal/model"
	"blackbear/internal/store"

	"github.com/egoist/mygo/ui"
)

// ---- 剪贴板 ----------------------------------------------------------------

// copy 记下一次复制请求，下一帧由 flushCopy 真正写入剪贴板。
func (a *App) copy(text, label string) {
	if text == "" {
		return
	}
	a.copyPending = text
	a.copyLabel = label
}

// flushCopy 在每帧开头处理复制请求。放在 notify 之前，复制成功的 Toast
// 才能在同一帧出现。
func (a *App) flushCopy(c *ui.Context) {
	if a.copyPending == "" {
		return
	}
	c.WriteClipboard(a.copyPending)
	label := a.copyLabel
	a.copyPending, a.copyLabel = "", ""
	if label == "" {
		label = "内容"
	}
	a.succeed("已复制" + label)
}

// ---- 页面级菜单 ------------------------------------------------------------

// pageMenu 返回当前页空白处的右键菜单；设置页没有。
func (a *App) pageMenu() func(*ui.Menu) {
	switch a.activePage {
	case pageMCP:
		return a.mcpPageMenu()
	case pageSkill:
		return a.skillPageMenu()
	case pageLibrary:
		return a.libraryPageMenu()
	case pageGroups:
		return a.groupPageMenu()
	}
	return nil
}

func (a *App) mcpPageMenu() func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("添加 MCP…").Disabled(busy).Chosen() {
			a.openAddForm()
		}
		if m.Item("重新扫描").Disabled(a.scanning).Chosen() {
			a.reload()
		}
		m.Separator()
		if m.Item("编辑扫描路径…").Chosen() {
			a.activePage = pageSettings
		}
	}
}

func (a *App) skillPageMenu() func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("导入 skill 目录…").Disabled(busy).Chosen() {
			a.openPrompt(promptImportSkill, "", "")
		}
		if m.Item("重新扫描").Disabled(a.scanning).Chosen() {
			a.reload()
		}
		m.Separator()
		if m.Item("清除搜索与筛选").Chosen() {
			a.query = ""
			a.skillFilter = 0
		}
		if m.Item("编辑扫描路径…").Chosen() {
			a.activePage = pageSettings
		}
	}
}

func (a *App) libraryPageMenu() func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("导入 mcp.json…").Disabled(busy).Chosen() {
			a.openPrompt(promptImportMCP, "", a.libMCPPath)
		}
		if m.Item("导入 skill 目录…").Disabled(busy).Chosen() {
			a.openPrompt(promptImportSkill, "", a.libSkillDir)
		}
		m.Separator()
		if m.Item("导出 mcp.json…").Disabled(busy || len(a.libMCPs) == 0).Chosen() {
			a.openPrompt(promptExportMCP, "", a.libExportPath)
		}
		if m.Item("刷新统计").Chosen() {
			a.refreshLibrary()
			a.succeed("库统计已刷新")
		}
		if m.Item("复制数据目录").Chosen() {
			a.copy(a.dataDir, "数据目录")
		}
	}
}

func (a *App) groupPageMenu() func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("新建组…").Disabled(busy).Chosen() {
			a.openGroupForm()
		}
		if m.Item("刷新网关状态").Chosen() {
			a.syncGroups()
		}
		if m.Item("复制网关地址").Disabled(a.gw == nil || a.gw.Addr() == "").Chosen() {
			a.copy(a.gw.Addr(), "网关地址")
		}
	}
}

// ---- 行菜单 ----------------------------------------------------------------

// mcpMenu 是一个 MCP 行的菜单：编辑 / 启停 / 探测 / 调用 / 导入 / 复制 / 移除。
func (a *App) mcpMenu(s model.MCPServer) func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("编辑信息…").Disabled(busy).Chosen() {
			a.openEditMCP(s)
		}

		enabled := s.Enabled != nil && *s.Enabled
		label := "启用"
		if enabled {
			label = "停用"
		}
		if m.Item(label).Disabled(busy).Chosen() {
			a.setMCPEnabled(s, !enabled)
		}
		m.Separator()

		if m.Item("探测并列出工具").Disabled(busy).Chosen() {
			a.selectedMCP = s.ID
			a.detailOpen = true
			a.probeSelected()
		}

		canCall := a.probeID == s.ID && len(a.probeRes.Tools) > 0
		callLabel := "调用工具…"
		if !canCall {
			callLabel = "调用工具…（先探测）"
		}
		if m.Item(callLabel).Disabled(busy || !canCall).Chosen() {
			a.selectedMCP = s.ID
			a.detailOpen = true
			a.openCall()
		}

		canImport := s.SourceKind == model.SourceKindFile && s.SourceFile != ""
		importLabel := "导入到库"
		if s.SourceKind == model.SourceKindLibrary {
			importLabel = "导入到库（已在库）"
		}
		if m.Item(importLabel).Disabled(busy || !canImport).Chosen() {
			a.selectedMCP = s.ID
			a.importSelectedMCP()
		}
		m.Separator()

		if m.Item("复制 ID").Chosen() {
			a.copy(s.ID, "ID")
		}
		if m.Item("复制端点").Chosen() {
			a.copy(endpoint(s), "端点")
		}
		if s.SourceFile != "" {
			if m.Item("复制来源路径").Chosen() {
				a.copy(s.SourceFile, "来源路径")
			}
		}
		m.Separator()

		if m.Item("移除 MCP…").Danger().Disabled(busy).Chosen() {
			a.removeMCP(s)
		}
	}
}

// skillMenu 是一个 SKILL 行的菜单：编辑 / 校验 / 导入 / 导出 / 复制 / 移除。
func (a *App) skillMenu(s model.Skill) func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""

		editLabel := "编辑 SKILL.md…"
		if s.Path == "" {
			editLabel = "编辑 SKILL.md…（没有可读路径）"
		}
		if m.Item(editLabel).Disabled(busy || s.Path == "").Chosen() {
			a.openSkillEdit(s)
		}

		if m.Item("重新校验").Disabled(busy || s.Path == "").Chosen() {
			a.selectedSk = s.ID
			a.validateSelectedSkill()
		}

		canImport := s.SourceKind != model.SourceKindLibrary && s.Path != ""
		importLabel := "导入到库"
		if s.SourceKind == model.SourceKindLibrary {
			importLabel = "导入到库（已在库）"
		}
		if m.Item(importLabel).Disabled(busy || !canImport).Chosen() {
			a.selectedSk = s.ID
			a.importSelectedSkill()
		}

		canExport := s.SourceKind == model.SourceKindLibrary
		exportLabel := "导出到目录…"
		if !canExport {
			exportLabel = "导出到目录…（仅库条目）"
		}
		if m.Item(exportLabel).Disabled(busy || !canExport).Chosen() {
			a.openPrompt(promptExportSkill, s.ID, a.libExportRoot)
		}
		m.Separator()

		if m.Item("复制路径").Disabled(s.Path == "").Chosen() {
			a.copy(s.Path, "路径")
		}
		if m.Item("复制 ID").Chosen() {
			a.copy(s.ID, "ID")
		}
		m.Separator()

		if m.Item("移除 SKILL…").Danger().Disabled(busy).Chosen() {
			a.removeSkill(s)
		}
	}
}

// groupMenu 是一个配置组行的菜单：编辑 / 启停 / 复制 / 导出 / 移除。
func (a *App) groupMenu(g model.Group) func(*ui.Menu) {
	return func(m *ui.Menu) {
		busy := a.busy != ""
		if m.Item("编辑组…").Disabled(busy).Chosen() {
			a.openGroupEdit(g)
		}

		running := a.groupStatus(g.ID).Running
		label := "启动端点"
		if running {
			label = "停止端点"
		}
		if m.Item(label).Disabled(busy).Chosen() {
			a.setGroupEnabled(g.ID, !running)
		}

		url := a.endpointURL(g.ID)
		urlLabel := "复制端点 URL"
		if url == "" {
			urlLabel = "复制端点 URL（端点未运行）"
		}
		if m.Item(urlLabel).Disabled(url == "").Chosen() {
			a.copy(url, "端点 URL")
		}

		if m.Item("导出 mcp.json…").Disabled(busy || len(g.Members) == 0).Chosen() {
			a.openPrompt(promptExportGroup, g.ID, a.exportPath)
		}
		m.Separator()

		if m.Item("移除配置组…").Danger().Disabled(busy).Chosen() {
			a.removeGroup(g)
		}
	}
}

// backupMenu 是库页备份行的菜单。
func (a *App) backupMenu(b store.Backup) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if m.Item("复制路径").Chosen() {
			a.copy(b.Path, "备份路径")
		}
		m.Separator()
		if m.Item("删除备份…").Danger().Disabled(a.busy != "").Chosen() {
			a.removeBackup(b)
		}
	}
}

// ---- 动作 ------------------------------------------------------------------

// setMCPEnabled 把启用状态写回来源（库或原 mcp.json），再重新扫描。
func (a *App) setMCPEnabled(s model.MCPServer, on bool) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	s.Enabled = &on
	storeRef := a.deps.Store

	runAsync(a, "更新 "+s.ID, func() (string, error) {
		if s.SourceKind == model.SourceKindLibrary {
			_, err := storeRef.AddMCPServerToLibrary(s)
			return "已保存到自建库", err
		}
		if s.SourceFile == "" {
			return "", fmt.Errorf("%s 没有来源文件，无法写回", s.ID)
		}
		_, err := storeRef.MergeMCPServerToFile(s, s.SourceFile)
		return "已写回 " + s.SourceFile, err
	}, func(msg string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		state := "已停用"
		if on {
			state = "已启用"
		}
		a.succeed(s.ID + " " + state + "；" + msg)
		a.reload()
		a.syncGroups()
	})
}

// askRemove 打开移除前的二次确认。action 只在用户点确认后执行。
func (a *App) askRemove(title, desc, ok string, action func()) {
	a.confirmTitle = title
	a.confirmDesc = desc
	a.confirmOK = ok
	a.confirmRemoveAction = action
	a.confirmRemove = true
}

// removeMCP 按来源移除一条 MCP：库条目删库（并清组引用），文件条目写回源 mcp.json。
func (a *App) removeMCP(s model.MCPServer) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	storeRef := a.deps.Store

	if s.SourceKind == model.SourceKindLibrary {
		a.askRemove("从自建库移除 "+s.ID+"？",
			"将从 library.json 删除该条，并从引用它的配置组里移除。库文件写前会自动备份。",
			"移除", func() {
				runAsync(a, "移除 MCP "+s.ID, func() (string, error) {
					return "", storeRef.DeleteMCPServerFromLibrary(s.ID)
				}, func(_ string, err error) {
					if err != nil {
						a.fail(err)
						return
					}
					a.succeed("已从自建库移除 " + s.ID)
					a.refreshLibrary()
					a.reload()
					// 删库时同步清了组成员：先刷新组列表，网关才不会按旧成员重建端点。
					a.reloadGroups()
					a.syncGroups()
				})
			})
		return
	}

	if s.SourceFile == "" {
		a.fail(fmt.Errorf("%s 没有来源文件，无法移除", s.ID))
		return
	}
	a.askRemove("从 mcp.json 移除 "+s.ID+"？",
		"将从\n"+s.SourceFile+"\n删除该条；写前自动备份为 *.bak-<时间戳>。",
		"移除", func() {
			runAsync(a, "移除 MCP "+s.ID, func() (string, error) {
				return "", storeRef.RemoveMCPServerFromFile(s.ID, s.SourceFile)
			}, func(_ string, err error) {
				if err != nil {
					a.fail(err)
					return
				}
				a.succeed("已从 " + s.SourceFile + " 移除 " + s.ID)
				a.refreshLibrary()
				a.reload()
				a.syncGroups()
			})
		})
}

// removeSkill 按来源移除一条 SKILL：库条目删库 + 搬走库内实体，文件条目先备份到
// <data>/trash 再删原文件。
func (a *App) removeSkill(s model.Skill) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	storeRef := a.deps.Store

	if s.SourceKind == model.SourceKindLibrary {
		a.askRemove("从自建库移除 "+s.ID+"？",
			"将删除 library.json 里的条目，并把 <data>/skills/"+s.ID+" 整个目录搬进 <data>/trash。",
			"移除", func() {
				runAsync(a, "移除 SKILL "+s.ID, func() (string, error) {
					return "", storeRef.DeleteSkillFromLibrary(s.ID)
				}, func(_ string, err error) {
					if err != nil {
						a.fail(err)
						return
					}
					a.succeed("已从自建库移除 " + s.ID)
					a.refreshLibrary()
					a.reload()
				})
			})
		return
	}

	if s.Path == "" {
		a.fail(fmt.Errorf("%s 没有可读路径，无法移除", s.ID))
		return
	}
	a.askRemove("从磁盘移除 "+s.ID+"？",
		"将把\n"+s.Path+"\n复制到 <data>/trash 后删除原文件；副本可手动恢复。",
		"移除", func() {
			runAsync(a, "移除 SKILL "+s.ID, func() (string, error) {
				return storeRef.DeleteSkillFile(s.Path)
			}, func(trash string, err error) {
				if err != nil {
					a.fail(err)
					return
				}
				a.succeed("已移除 " + s.ID + "；副本在 " + trash)
				a.refreshLibrary()
				a.reload()
			})
		})
}

// removeGroup 删除配置组并让网关收敛（端点随之停止）。
func (a *App) removeGroup(g model.Group) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	a.askRemove("删除配置组 "+g.ID+"？",
		"将删除该组并停止端点 /mcp/"+g.ID+"。库文件写前会自动备份。",
		"删除", func() {
			if err := a.deps.Store.DeleteGroup(g.ID); err != nil {
				a.fail(err)
				return
			}
			a.groups, _ = a.deps.Store.ListGroups()
			a.groupSel = keepOrPick(a.groupSel, groupIDs(a.groups))
			a.pickDefaults()
			a.succeed("已删除配置组 " + g.ID)
			a.refreshLibrary()
			a.syncGroups()
		})
}

// removeBackup 删除一条备份（只允许数据目录内的 *.bak-*）。
func (a *App) removeBackup(b store.Backup) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	a.askRemove("删除备份？", "将删除\n"+b.Path+"\n此操作不可撤销。", "删除", func() {
		if err := a.deps.Store.DeleteBackup(b.Path); err != nil {
			a.fail(err)
			return
		}
		a.refreshLibrary()
		a.succeed("已删除备份 " + b.Path)
	})
}

// reloadGroups 重新读库里的配置组，并保证选中项仍有效。
func (a *App) reloadGroups() {
	if a.deps.Store == nil {
		return
	}
	if gs, err := a.deps.Store.ListGroups(); err == nil {
		a.groups = gs
		a.groupSel = keepOrPick(a.groupSel, groupIDs(a.groups))
		a.pickDefaults()
	}
}

// groupIDs 支撑删除组之后的"选中项失效重挑"。
func groupIDs(groups []model.Group) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.ID)
	}
	return out
}
