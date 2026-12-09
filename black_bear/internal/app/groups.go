package app

// 本文件是配置组页与新建组弹层：组 = 库里 MCP 的具名集合，网关按 id 暴露成 /mcp/{id}。

import (
	"fmt"
	"strings"

	"blackbear/internal/gateway"
	"blackbear/internal/model"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// groupsPage 是配置组列表页。
func (a *App) groupsPage(c *ui.Context, tk *theme.Tokens) {
	a.pageHeader(c, tk, "配置组",
		"每个组是一个可直接连的 MCP 端点：/mcp/{组名}，同时支持 SSE 与 Streamable HTTP。",
		lucide.Grid2X2(), func() {
			if a.gw != nil && a.gw.Addr() != "" {
				display.Tag(c, "网关 "+a.gw.Addr(), display.TagProps{
					Size: theme.Small, Variant: display.TagBorderless, Color: display.TagGray, Icon: lucide.Globe(),
				})
			}
			display.Tag(c, fmt.Sprintf("%d 个", len(a.groups)), display.TagProps{
				Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray, Icon: lucide.Grid2X2(),
			})
			if action.Button(c, "新建组", action.ButtonProps{Size: theme.Small}).Clicked() {
				a.openGroupForm()
			}
		})

	if len(a.groups) == 0 {
		a.emptyState(c, tk, lucide.Grid2X2(), "还没有配置组",
			"先把 MCP 导入自建库，再建一个组；组会以 /mcp/{id} 暴露成端点。", func() {
				ui.Row(c).Gap(8).Children(func() {
					if action.Button(c, "去库页导入", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
						a.activePage = pageLibrary
					}
					if action.Button(c, "新建组", action.ButtonProps{Size: theme.Small}).Clicked() {
						a.openGroupForm()
					}
				})
			})
		return
	}

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(10, 14, 18, 14).Gap(6).Children(func() {
			rows := make([]rowSpec, 0, len(a.groups))
			for _, g := range a.groups {
				st := a.groupStatus(g.ID)
				label, danger := groupStateLabel(st)
				rows = append(rows, rowSpec{
					Key:         g.ID,
					Label:       g.Name,
					Description: fmt.Sprintf("%d 成员 · %d 工具 · /mcp/%s", len(g.Members), st.Tools, g.ID),
					Icon:        lucide.Grid2X2(),
					Extra:       label,
					Danger:      danger,
					Menu:        a.groupMenu(g),
				})
			}
			if clicked := a.listView(c, tk, rows, a.groupSel); clicked != "" {
				a.groupSel = clicked
				a.detailOpen = true
			}
		})
	})
	area.Grow(1).FillWidth()
}

// groupStatus 返回某个组的网关状态（没有网关时为"未运行"）。
func (a *App) groupStatus(id string) gateway.Status {
	for _, st := range a.gwStatus {
		if strings.EqualFold(st.GroupID, id) {
			return st
		}
	}
	return gateway.Status{GroupID: id, Running: false}
}

// groupStateLabel 把状态压成列表右端的短标签。
func groupStateLabel(st gateway.Status) (label string, danger bool) {
	switch {
	case st.Running && st.Tools > 0:
		return "运行中", false
	case st.Running && st.Tools == 0:
		return "运行中 · 0 工具", true
	case st.ErrText != "":
		return "启动失败", true
	default:
		return "未运行", false
	}
}

// groupRunningLabel 是状态条用的简短汇总，如 " · 1 运行"。
func groupRunningLabel(st []gateway.Status) string {
	n := 0
	for _, s := range st {
		if s.Running {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(" · %d 运行", n)
}

// groupDetail 是右侧详情：端点、成员状态、启停与导出。
func (a *App) groupDetail(c *ui.Context, tk *theme.Tokens) {
	g, ok := a.findGroup(a.groupSel)
	if !ok {
		a.emptyDetail(c, tk)
		return
	}
	st := a.groupStatus(g.ID)

	a.detailHeader(c, tk, lucide.Grid2X2(), g.Name, func() {
		if st.Running {
			display.Tag(c, "运行中", display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Color: display.TagSuccess,
			})
		} else {
			display.Tag(c, "未运行", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray})
		}
		display.Tag(c, fmt.Sprintf("%d 工具", st.Tools), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray,
		})
	}, g.ID)

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
			endpoint := "未运行"
			if st.Running {
				endpoint = a.endpointURL(g.ID)
			}
			a.fieldCopy(c, tk, "端点", endpoint, endpoint)

			ui.Row(c).Gap(4).Children(func() {
				display.Tag(c, "SSE", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray})
				display.Tag(c, "Streamable HTTP", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray})
				display.Tag(c, "仅本机", display.TagProps{Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray})
			})
			display.Text(c, "SSE：GET 建立事件流，消息走 POST /mcp/{id}/message；Streamable HTTP：单端点 POST。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})

			layout.Divider(c, layout.DividerProps{Label: fmt.Sprintf("成员 · %d", len(g.Members))})
			a.drawGroupMembers(c, tk, st)

			ui.Row(c).Gap(8).Children(func() {
				busy := a.busy != ""
				if st.Running {
					stop := action.Button(c, "停止端点", action.ButtonProps{Size: theme.Small})
					if stop.Clicked() {
						a.setGroupEnabled(g.ID, false)
					}
				} else {
					start := action.Button(c, "启动端点", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
					if start.Clicked() {
						a.setGroupEnabled(g.ID, true)
					}
				}
				if busy {
					// 导出走异步，按钮在忙时禁用（与库页一致）。
				}
			})
			if a.busy != "" {
				a.busyLine(c, tk)
			}

			layout.Divider(c, layout.DividerProps{Label: "导出"})
			display.Text(c, "把本组成员导出成一份 mcp.json（成员必须是库里的 id）。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
			ui.Row(c).Gap(6).Children(func() {
				field.Input(c, &a.exportPath, field.InputProps{Size: theme.Small, Placeholder: "目标 mcp.json 路径"}).Grow(1)
				exp := action.Button(c, "导出", action.ButtonProps{Size: theme.Small})
				if a.busy != "" || a.exportPath == "" {
					exp.Disabled(true)
				}
				if exp.Clicked() {
					a.exportGroup(g.ID)
				}
			})

			display.Text(c, "端点只提供 mcp_tool_list / mcp_tool_info / mcp_tool_call 三个元工具；成员工具按 server + tool 调用。成员变化会重建端点，旧会话失效。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
		})
	})
	area.Grow(1).FillWidth()
}

// groupMembers 画成员与它们的连接状态。
func (a *App) drawGroupMembers(c *ui.Context, tk *theme.Tokens, st gateway.Status) {
	if len(st.Members) == 0 {
		display.Text(c, "端点未运行；启动后会逐个连接成员。",
			display.TextProps{FontSize: 11, Type: display.TextSecondary, Rows: 2})
		return
	}
	for _, m := range st.Members {
		m := m
		block := layout.Block(c, layout.BlockProps{Variant: layout.BlockFilled}).Padding(7)
		block.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if m.Connected {
					ui.Icon(c, lucide.CheckCircle()).FontSize(12).TextColor(tk.Success)
				} else {
					ui.Icon(c, lucide.CircleAlert()).FontSize(12).TextColor(tk.Error)
				}
				display.Text(c, m.ID, display.TextProps{Code: true, Strong: true, FontSize: 11}).Grow(1)
				display.Text(c, fmt.Sprintf("%d 工具", m.Tools), display.TextProps{FontSize: 10, Type: display.TextSecondary})
			})
			if m.Err != "" {
				display.Text(c, m.Err, display.TextProps{FontSize: 10, Type: display.TextDanger, Rows: 2})
			}
		})
	}
}

// findGroup 按 id 取组。
func (a *App) findGroup(id string) (model.Group, bool) {
	for _, g := range a.groups {
		if strings.EqualFold(g.ID, id) {
			return g, true
		}
	}
	return model.Group{}, false
}

// endpointURL 拼出组端点（网关未启动时给占位）。
func (a *App) endpointURL(id string) string {
	if a.gw == nil {
		return ""
	}
	return a.gw.EndpointURL(id)
}

// setGroupEnabled 启停端点：先落库 enabled，再让网关收敛。
func (a *App) setGroupEnabled(id string, enabled bool) {
	g, ok := a.findGroup(id)
	if !ok || a.deps.Store == nil {
		return
	}
	g.Enabled = enabled
	if err := a.deps.Store.UpsertGroup(g); err != nil {
		a.fail(err)
		return
	}
	a.groups, _ = a.deps.Store.ListGroups()
	a.succeed(fmt.Sprintf("%s %s", g.ID, map[bool]string{true: "端点已启动", false: "端点已停止"}[enabled]))
	a.syncGroups()
}

// exportGroup 把组导出成 mcp.json（异步，避免阻塞）。
func (a *App) exportGroup(id string) {
	if a.deps.Store == nil {
		return
	}
	path := a.exportPath
	runAsync(a, "导出组 "+id, func() (int, error) {
		return a.deps.Store.ExportGroupMCP(id, path)
	}, func(n int, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.succeed(fmt.Sprintf("已导出 %d 条到 %s", n, path))
	})
}

// ---- 新建组弹层 ------------------------------------------------------------

// openGroupForm 打开"新建配置组"表单。
func (a *App) openGroupForm() {
	a.groupOpen = true
	a.groupEdit = false
	a.groupID = ""
	a.groupName = ""
	a.groupMembers = nil
	a.groupFormErr = ""
	a.loadGroupCandidates()
}

// openGroupEdit 打开"编辑配置组"表单：id 只读，名称与成员可改，启用状态保留。
func (a *App) openGroupEdit(g model.Group) {
	a.groupOpen = true
	a.groupEdit = true
	a.groupID = g.ID
	a.groupName = g.Name
	a.groupMembers = append([]string(nil), g.Members...)
	a.groupFormErr = ""
	a.loadGroupCandidates()
}

func (a *App) loadGroupCandidates() {
	a.groupCandidates = nil
	if a.deps.Store == nil {
		return
	}
	if servers, err := a.deps.Store.ListMCPServers(""); err == nil {
		a.groupCandidates = servers
	}
}

// groupDialog 画新建/编辑组表单。
func (a *App) groupDialog(c *ui.Context) {
	if !a.groupOpen {
		return
	}
	title := "新建配置组"
	okText := "创建并启动"
	if a.groupEdit {
		title = "编辑配置组 · " + a.groupID
		okText = "保存"
	}
	ok := feedback.Modal(c, &a.groupOpen, feedback.ModalProps{
		Title:      title,
		Width:      540,
		OkText:     okText,
		CancelText: "取消",
	}, func() {
		ui.Column(c).Gap(10).Children(func() {
			if a.groupEdit {
				display.Text(c, "组 id（不可修改：端点路径按 id 暴露）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
				display.Text(c, a.groupID, display.TextProps{FontSize: 12, Code: true, Strong: true})
			} else {
				display.Text(c, "组 id（URL 路径用，只允许小写字母/数字/-/_）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
				field.Input(c, &a.groupID, field.InputProps{Size: theme.Small, Placeholder: "daily"})
			}
			display.Text(c, "名称", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.Input(c, &a.groupName, field.InputProps{Size: theme.Small, Placeholder: "日常"})
			display.Text(c, "成员（来自自建库）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			if len(a.groupCandidates) == 0 {
				display.Text(c, "库里还没有 MCP，先去库页导入。", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			}
			ui.Column(c).Gap(4).Children(func() {
				for _, srv := range a.groupCandidates {
					srv := srv
					checked := containsFold(a.groupMembers, srv.ID)
					ui.Checkbox(c, &checked, fmt.Sprintf("%s · %s", srv.ID, srv.Transport))
					if checked != containsFold(a.groupMembers, srv.ID) {
						if checked {
							a.groupMembers = append(a.groupMembers, srv.ID)
						} else {
							a.groupMembers = removeFold(a.groupMembers, srv.ID)
						}
					}
				}
			})
			if missing := a.missingGroupMembers(); len(missing) > 0 {
				display.Text(c, "成员不在库里，保存后会显示为连接失败："+strings.Join(missing, ", "),
					display.TextProps{FontSize: 10, Type: display.TextWarning, Rows: 2})
			}
			if a.groupFormErr != "" {
				feedback.Alert(c, "保存失败", feedback.AlertProps{Type: feedback.Error, Description: a.groupFormErr})
			}
			tail := "创建后会立即启动端点 /mcp/{id}。"
			if a.groupEdit {
				tail = "保存后会按新成员重建端点，旧会话失效。"
			}
			display.Text(c, tail, display.TextProps{FontSize: 10, Type: display.TextSecondary})
		})
	})
	if ok {
		a.saveGroup()
	}
}

// missingGroupMembers 返回当前编辑的成员里、库中已不存在的 id。
func (a *App) missingGroupMembers() []string {
	if len(a.groupMembers) == 0 {
		return nil
	}
	have := make(map[string]struct{}, len(a.groupCandidates))
	for _, s := range a.groupCandidates {
		have[strings.ToLower(s.ID)] = struct{}{}
	}
	var out []string
	for _, m := range a.groupMembers {
		if _, ok := have[strings.ToLower(m)]; !ok {
			out = append(out, m)
		}
	}
	return out
}

// saveGroup 校验并落库；成功后同步网关。编辑时保留原有启用状态。
func (a *App) saveGroup() {
	id := strings.TrimSpace(a.groupID)
	if !model.ValidGroupID(id) {
		a.groupFormErr = "组 id 不合法：只允许 1..32 位小写字母、数字、- 与 _"
		a.groupOpen = true
		return
	}
	enabled := true
	if a.groupEdit {
		if old, ok := a.findGroup(id); ok {
			enabled = old.Enabled
		}
	}
	g := model.Group{ID: id, Name: strings.TrimSpace(a.groupName), Members: a.groupMembers, Enabled: enabled}
	if a.deps.Store != nil {
		if err := a.deps.Store.UpsertGroup(g); err != nil {
			a.groupFormErr = err.Error()
			a.groupOpen = true
			return
		}
		a.groups, _ = a.deps.Store.ListGroups()
	}
	a.groupSel = id
	a.groupFormErr = ""
	msg := "已创建配置组 " + id
	if a.groupEdit {
		msg = "已保存配置组 " + id
	}
	a.succeed(msg)
	a.syncGroups()
}

func containsFold(set []string, v string) bool {
	for _, s := range set {
		if strings.EqualFold(s, v) {
			return true
		}
	}
	return false
}

func removeFold(set []string, v string) []string {
	out := set[:0]
	for _, s := range set {
		if !strings.EqualFold(s, v) {
			out = append(out, s)
		}
	}
	return out
}
