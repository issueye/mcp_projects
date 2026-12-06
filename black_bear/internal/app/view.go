package app

import (
	"fmt"
	"time"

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

// 标题栏与页面头的固定高度。两处都按内容排版,这里只保证不塌陷。
const (
	titleBarMinH = 44
	pageHeaderH  = 56
)

// view 是 MyGo 每帧调用的入口。
//
// 第一行必须是 appTheme.Apply(c):它按系统明暗挑"墨 · 纸"这套黑白 Token,
// 后面所有 tk.* 才取到对的值(见 theme.go)。
func (a *App) view(c *ui.Context) {
	appTheme.Apply(c)
	tk := theme.TokensOf(c)

	a.notify(c)

	ui.Column(c).Fill().Background(tk.BgLayout).AlignItems(ui.Stretch).Children(func() {
		a.titleBar(c, tk)
		a.body(c, tk)
		a.statusBar(c, tk)
	})

	// 弹窗与确认框画在最上层;Toast 再压在它们上面,保证"结果"能被看见。
	a.callDialog(c)
	a.addDialog(c)
	a.groupDialog(c)
	a.skillViewDialog(c)
	feedback.ToastHost(c, feedback.ToastHostProps{Placement: feedback.ToastBottomRight})
}

// notify 把最近一次失败或成功以 Lobe Toast 呈现;同一条消息只弹一次。
func (a *App) notify(c *ui.Context) {
	if a.lastErr != "" && a.lastErr != a.toastErr {
		a.toastErr = a.lastErr
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "操作失败",
			Description: clip(a.lastErr, 200),
			Type:        feedback.ToastError,
			Timeout:     6 * time.Second,
		})
	}
	if a.notice != "" && a.noticeSeq != a.shownSeq {
		a.shownSeq = a.noticeSeq
		feedback.ShowToast(c, feedback.ToastProps{
			Title:       "完成",
			Description: clip(a.notice, 200),
			Type:        feedback.ToastSuccess,
			Timeout:     4 * time.Second,
		})
	}
}

// ---- 标题栏 ----------------------------------------------------------------

func (a *App) titleBar(c *ui.Context, tk *theme.Tokens) {
	bar := c.TitleBar()
	h := bar.Height
	if h < titleBarMinH {
		h = titleBarMinH
	}
	// macOS 的红绿灯在左,Windows/Linux 的按钮在右:两侧都让出原生控件。
	left := float32(10)
	if bar.Left > 0 {
		left = bar.Left + 10
	}

	ui.Row(c).Height(h).Padding(0, bar.Right+10, 0, left).Gap(12).AlignItems(ui.Center).
		Background(tk.BgContainer).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		DragWindow().Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			a.brandMark(c, tk)
			display.Text(c, "black_bear", display.TextProps{Strong: true, FontSize: 14})
			display.Tag(c, "本地 MCP · SKILL", display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Color: display.TagGray,
			})
		})

		// 搜索框在大屏上居中且不无限拉宽:过宽会让"搜索"看起来像主内容。
		ui.Row(c).Grow(1).Justify(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MaxWidth(440).MinWidth(180).Children(func() {
				field.SearchBar(c, &a.query, field.SearchBarProps{
					Placeholder: "搜索 MCP 或 SKILL…",
					ShortKey:    "mod+k",
					Size:        theme.Small,
				})
			})
		})

		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			refresh := action.ActionIcon(c, lucide.RotateCw(), action.ActionIconProps{
				Variant:   action.ActionIconBorderless,
				BlockSize: 30,
				GlyphSize: 14,
				Title:     "重新扫描",
			})
			if a.scanning {
				refresh.Disabled(true)
			}
			if refresh.Clicked() {
				a.reload()
			}
		})
	})
}

// brandMark 是窗口左上角的 b.ear 标志。浅色主题用墨块版，深色主题用纸块版；
// 两个内嵌 PNG 解码失败时退回原来的 "bb" 墨块文字，保证界面不空。
func (a *App) brandMark(c *ui.Context, tk *theme.Tokens) {
	if bmp := brandBitmap(tk); bmp != nil {
		ui.Image(c, bmp).Size(30, 30)
		return
	}
	ui.Row(c).Size(26, 26).Radius(6).Background(tk.Primary).Center().Children(func() {
		ui.Text(c, "bb").FontSize(11).FontWeight(600).TextColor(tk.PrimaryForeground)
	})
}

// ---- 主体 ------------------------------------------------------------------

func (a *App) body(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
		a.sideNav(c, tk)
		ui.Column(c).Grow(1).MinWidth(0).AlignItems(ui.Stretch).Children(func() {
			switch a.activePage {
			case pageMCP:
				a.mcpPage(c, tk)
			case pageSkill:
				a.skillPage(c, tk)
			case pageLibrary:
				a.libraryPage(c, tk)
			case pageGroups:
				a.groupsPage(c, tk)
			case pageSettings:
				a.settingsPage(c, tk)
			default:
				a.libraryPage(c, tk)
			}
		})
		// 详情面板只服务有"选中项"的页面;库/设置页不留空白栏,
		// 连选中项都没有时(空库/扫描不到)也整页铺满。
		if pageHasDetail(a.activePage) && a.pageHasSelection() {
			a.detailPanel(c, tk)
		}
	})
}

// sideNav 是左侧可折叠导航。List 的 Collapse 跟随 SideNavState.Collapse,
// 折叠时行会滑成只有图标的方块。
//
// 品牌名只放在标题栏一处;这里放一个"视图"小标题 + 四项导航 + 数据目录,
// 折叠后只剩图标栏与顶部的小熊标记,不再出现被截断的路径文字。
func (a *App) sideNav(c *ui.Context, tk *theme.Tokens) {
	items := []display.ListItem{
		{Key: pageMCP, Label: "MCP 服务", Extra: fmt.Sprintf("%d", len(a.servers)), Icon: lucide.Plug()},
		{Key: pageSkill, Label: "SKILL", Extra: fmt.Sprintf("%d", len(a.skills)), Icon: lucide.BookOpen()},
		{Key: pageLibrary, Label: "库", Extra: fmt.Sprintf("%d", a.libStats.MCPServers+a.libStats.Skills), Icon: lucide.Library()},
		{Key: pageGroups, Label: "配置组", Extra: fmt.Sprintf("%d", len(a.groups)), Icon: lucide.Grid2X2()},
		{Key: pageSettings, Label: "设置", Icon: lucide.Settings()},
	}

	layout.DraggableSideNav(c, &a.navWidth, &a.navExpanded, layout.DraggableSideNavProps{
		MinWidth:                64,
		ShowHandleWhenCollapsed: true,
		// 用白面填充整列：默认的 BgLayout 会和主区canvas同色，左栏看起来"没到底"。
		Background: tk.BgContainer,
		Header: func(nav layout.SideNavState) {
			if nav.Expanded {
				display.Text(c, "视图", display.TextProps{
					FontSize: 10, Type: display.TextSecondary,
				}).Margin(12, 12, 4, 10)
				return
			}
			ui.Row(c).Height(36).Center().Children(func() { a.brandMark(c, tk) })
		},
		Footer: func(nav layout.SideNavState) {
			if !nav.Expanded {
				return
			}
			layout.Divider(c, layout.DividerProps{})
			a.dataDirFooter(c, tk)
		},
	}, func(nav layout.SideNavState) {
		// 展开时留 8px 内边距；收缩成图标栏时去掉左右内边距，
		// 让 List 自己按 RailWidth 把图标居中，否则会被内边距挤到左边。
		pad := float32(8)
		if !nav.Expanded || nav.Collapse > 0.5 {
			pad = 0
		}
		ui.Column(c).Fill().Padding(pad).Children(func() {
			if clicked := display.List(c, display.ListProps{
				Items:     items,
				Active:    a.activePage,
				Variant:   display.ListBorderless,
				Collapse:  nav.Collapse,
				RailWidth: nav.RailWidth,
			}); clicked != "" {
				a.activePage = clicked
			}
		})
	})
}

// dataDirFooter 显示当前数据目录,并给一个复制按钮。
// 路径常常比侧栏宽,这里允许换行显示两行,不再二次截断。
func (a *App) dataDirFooter(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Padding(10, 10).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.Folder()).FontSize(13).TextColor(tk.TextTertiary)
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			display.Text(c, "数据目录", display.TextProps{FontSize: 10, Type: display.TextSecondary})
			display.Text(c, a.dataDir, display.TextProps{
				FontSize: 10, Code: true, Type: display.TextSecondary, Rows: 2,
			})
		})
		action.CopyButton(c, a.dataDir, action.CopyButtonProps{Size: theme.Small})
	})
}

// ---- 页面 ------------------------------------------------------------------

func (a *App) mcpPage(c *ui.Context, tk *theme.Tokens) {
	a.pageHeader(c, tk, "MCP 服务", "本机 mcp.json 里发现的 MCP server,以及自建库里的副本。", lucide.Plug(), func() {
		display.Tag(c, fmt.Sprintf("%d 个", len(a.servers)), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray, Icon: lucide.Plug(),
		})
		if action.Button(c, "添加 MCP", action.ButtonProps{Size: theme.Small}).Clicked() {
			a.openAddForm()
		}
	})

	list := a.filterMCP()
	if len(list) == 0 {
		if len(a.servers) == 0 {
			a.emptyState(c, tk, lucide.Plug(), "还没有扫描到 MCP",
				"检查 ~/.adago/mcp.json 是否存在,或用 -data 指定数据目录后重启。", func() {
					ui.Row(c).Gap(8).Children(func() {
						if action.Button(c, "重新扫描", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
							a.reload()
						}
						if action.Button(c, "去设置页", action.ButtonProps{Size: theme.Small}).Clicked() {
							a.activePage = pageSettings
						}
					})
				})
		} else {
			a.emptyState(c, tk, lucide.Search(), "没有匹配的 MCP",
				fmt.Sprintf("当前搜索 %q 没有命中 %d 个 MCP 中的任何一个;清空搜索框可看全部。",
					a.query, len(a.servers)), func() {
					if action.Button(c, "清空搜索", action.ButtonProps{Size: theme.Small}).Clicked() {
						a.query = ""
					}
				})
		}
		return
	}

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(10, 14, 18, 14).Gap(6).Children(func() {
			items := make([]display.ListItem, 0, len(list))
			for _, s := range list {
				desc := s.Transport + " · " + clipPath(endpoint(s), 72)
				if s.SourceKind == model.SourceKindLibrary {
					desc += " · 库副本"
				}
				items = append(items, display.ListItem{
					Key:         s.ID,
					Label:       s.ID,
					Description: desc,
					Icon:        transportIcon(s),
					Extra:       enabledLabel(s),
				})
			}
			if clicked := display.List(c, display.ListProps{
				Items:   items,
				Active:  a.selectedMCP,
				Variant: display.ListOutlined,
				Compact: true,
			}); clicked != "" {
				a.selectedMCP = clicked
				a.detailOpen = true
			}
		})
	})
	area.Grow(1).FillWidth()
}

func (a *App) skillPage(c *ui.Context, tk *theme.Tokens) {
	a.pageHeader(c, tk, "SKILL", "磁盘上的 SKILL.md 与自建库里的副本,含校验结果。", lucide.BookOpen(), func() {
		display.Tag(c, fmt.Sprintf("%d 个", len(a.skills)), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray, Icon: lucide.BookOpen(),
		})
		action.Segmented(c, &a.skillFilter, []string{"全部", "仅有 issue"}, action.SegmentedProps{
			Variant: action.SegmentedOutlined, Size: theme.Small,
		})
		imp := action.Button(c, "导入技能", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
		if a.busy != "" {
			imp.Disabled(true)
		}
		if imp.Clicked() {
			a.pickSkillDir()
		}
	})

	list := a.filterSkills()
	if len(list) == 0 {
		if len(a.skills) == 0 {
			a.emptyState(c, tk, lucide.BookOpen(), "还没有扫描到 SKILL",
				"把 skillRoots 配到设置页,或直接选一个技能目录导入自建库。", func() {
					ui.Row(c).Gap(8).Children(func() {
						imp := action.Button(c, "导入技能目录", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
						if a.busy != "" {
							imp.Disabled(true)
						}
						if imp.Clicked() {
							a.pickSkillDir()
						}
						if action.Button(c, "去设置页", action.ButtonProps{Size: theme.Small}).Clicked() {
							a.activePage = pageSettings
						}
					})
				})
		} else {
			a.emptyState(c, tk, lucide.Search(), "没有符合条件的 SKILL",
				"当前搜索与「仅有 issue」筛选把全部条目都过滤掉了;清除条件即可看全部。", func() {
					if action.Button(c, "清除筛选", action.ButtonProps{Size: theme.Small}).Clicked() {
						a.query = ""
						a.skillFilter = 0
					}
				})
		}
		return
	}

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(10, 14, 18, 14).Gap(6).Children(func() {
			items := make([]display.ListItem, 0, len(list))
			for _, s := range list {
				label, danger := issueSummary(s.Issues)
				name := s.Name
				if name == "" {
					name = s.ID
				}
				desc := clip(s.Description, 80)
				if s.SourceKind == model.SourceKindLibrary {
					desc += " · 库副本"
				}
				items = append(items, display.ListItem{
					Key:         s.ID,
					Label:       name,
					Description: desc,
					Icon:        lucide.BookOpen(),
					Extra:       label,
					Danger:      danger,
				})
			}
			if clicked := display.List(c, display.ListProps{
				Items:   items,
				Active:  a.selectedSk,
				Variant: display.ListOutlined,
				Compact: true,
			}); clicked != "" {
				a.selectedSk = clicked
				a.detailOpen = true
			}
		})
	})
	area.Grow(1).FillWidth()
}

// pageHeader 是页面顶部的标题条:图标 + 标题 + 一句说明 + 右侧动作。
// actions 为 nil 时不画右侧区域。
func (a *App) pageHeader(c *ui.Context, tk *theme.Tokens, title, desc string, icon *ui.SVG, actions func()) {
	ui.Row(c).MinHeight(pageHeaderH).PaddingX(16).PaddingY(8).Gap(10).AlignItems(ui.Center).
		Background(tk.BgContainer).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Row(c).Size(30, 30).Radius(8).Background(tk.BgContainer).
			BorderWidth(1).BorderColor(tk.Border).Center().Children(func() {
			ui.Icon(c, icon).FontSize(15).TextColor(tk.Text)
		})
		ui.Column(c).Grow(1).Gap(1).Children(func() {
			display.Text(c, title, display.TextProps{Strong: true, FontSize: 16})
			display.Text(c, desc, display.TextProps{FontSize: 11, Type: display.TextSecondary, Rows: 1})
		})
		if actions != nil {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(actions)
		}
	})
}

// emptyState 是"这一页没有数据"的 Lobe Empty。不许白屏;
// action 里放下一步按钮(重新扫描 / 去设置 / 清空条件)。
func (a *App) emptyState(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, desc string, action func()) {
	ui.Column(c).Grow(1).Center().Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        icon,
			Title:       title,
			Description: desc,
			Action:      action,
		})
	})
}

// issueSummary 把 issue 列表压成列表右端的短标签。
func issueSummary(issues []model.Issue) (label string, danger bool) {
	errs, warns := issueCount(issues)
	switch {
	case errs > 0:
		return fmt.Sprintf("%d error", errs), true
	case warns > 0:
		return fmt.Sprintf("%d warn", warns), false
	}
	return "无 issue", false
}

// issueTag 把 issue 摘要画成详情头里的状态标签。
func (a *App) issueTag(c *ui.Context, issues []model.Issue) {
	errs, warns := issueCount(issues)
	switch {
	case errs > 0:
		display.Tag(c, fmt.Sprintf("%d error", errs), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagError,
		})
	case warns > 0:
		display.Tag(c, fmt.Sprintf("%d warn", warns), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagWarning,
		})
	default:
		display.Tag(c, "通过", display.TagProps{
			Size: theme.Small, Variant: display.TagBorderless, Color: display.TagSuccess,
		})
	}
}

func transportIcon(s model.MCPServer) *ui.SVG {
	switch s.Transport {
	case model.TransportStdio:
		return lucide.Terminal()
	case model.TransportHTTP, model.TransportStream:
		return lucide.Globe()
	default:
		return lucide.Network()
	}
}
