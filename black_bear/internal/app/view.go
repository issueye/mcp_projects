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

// view 是 MyGo 每帧调用的入口。
//
// 第一行必须是 theme.Apply(c):它按系统明暗挑主题,后面所有 tk.* 才取到对的值。
func (a *App) view(c *ui.Context) {
	theme.Apply(c)
	tk := theme.TokensOf(c)

	a.notify(c)

	ui.Column(c).Fill().Background(tk.BgLayout).AlignItems(ui.Stretch).Children(func() {
		a.titleBar(c, tk)
		a.body(c, tk)
		a.statusBar(c, tk)
	})

	// 弹窗与确认框画在最上层;Toast 再压在它们上面,保证"结果"能被看见。
	a.callDialog(c)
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
	if h < 40 {
		h = 40
	}
	// macOS 的红绿灯在左,Windows/Linux 的按钮在右:两侧都让出原生控件。
	left := float32(8)
	if bar.Left > 0 {
		left = bar.Left + 8
	}

	ui.Row(c).Height(h).Padding(0, bar.Right+8, 0, left).Gap(8).AlignItems(ui.Center).
		Background(tk.BgLayout).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		DragWindow().Children(func() {
		display.Avatar(c, "black_bear", display.AvatarProps{
			Size: 22, Shape: display.AvatarSquare, Fallback: display.AvatarText,
		})
		display.Text(c, "black_bear", display.TextProps{Strong: true, FontSize: 12})
		display.Tag(c, "MCP + SKILL", display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagInfo,
		})

		ui.Row(c).Grow(1).Justify(ui.Center).Children(func() {
			field.SearchBar(c, &a.query, field.SearchBarProps{
				Placeholder: "搜索 MCP 或 SKILL…",
				ShortKey:    "mod+k",
				Size:        theme.Small,
			})
		})

		spin := a.scanning
		refresh := action.ActionIcon(c, lucide.RotateCw(), action.ActionIconProps{
			Variant:   action.ActionIconBorderless,
			BlockSize: 28,
			GlyphSize: 14,
			Title:     "重新扫描",
		})
		if spin {
			refresh.Disabled(true)
		}
		if refresh.Clicked() {
			a.reload()
		}
	})
}

// ---- 主体 ------------------------------------------------------------------

func (a *App) body(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
		a.sideNav(c, tk)
		ui.Column(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
			switch a.activePage {
			case pageMCP:
				a.mcpPage(c, tk)
			case pageSkill:
				a.skillPage(c, tk)
			case pageLibrary:
				a.libraryPage(c, tk)
			case pageSettings:
				a.settingsPage(c, tk)
			default:
				a.libraryPage(c, tk)
			}
		})
		a.detailPanel(c, tk)
	})
}

// sideNav 是左侧可折叠导航。List 的 Collapse 跟随 SideNavState.Collapse,
// 折叠时行会滑成只有图标的方块。
func (a *App) sideNav(c *ui.Context, tk *theme.Tokens) {
	layout.DraggableSideNav(c, &a.navWidth, &a.navExpanded, layout.DraggableSideNavProps{
		MinWidth:                56,
		ShowHandleWhenCollapsed: true,
	}, func(nav layout.SideNavState) {
		ui.Column(c).Fill().Background(tk.BgElevated).Children(func() {
			if nav.Expanded {
				ui.Column(c).Padding(8, 8).Gap(8).Children(func() {
					display.Text(c, "black_bear", display.TextProps{
						Strong: true, FontSize: 13, Rows: 1,
					})
					display.Text(c, a.dataDir, display.TextProps{
						FontSize: 10, Type: display.TextSecondary, Rows: 2,
					})
				})
				layout.Divider(c, layout.DividerProps{})
			}

			items := []display.ListItem{
				{Key: pageMCP, Label: "MCP 服务", Description: fmt.Sprintf("%d 个", len(a.servers)), Icon: lucide.Plug()},
				{Key: pageSkill, Label: "SKILL", Description: fmt.Sprintf("%d 个", len(a.skills)), Icon: lucide.BookOpen()},
				{Key: pageLibrary, Label: "库", Icon: lucide.Library()},
				{Key: pageSettings, Label: "设置", Icon: lucide.Settings()},
			}
			if clicked := display.List(c, display.ListProps{
				Items:     items,
				Active:    a.activePage,
				Variant:   display.ListBorderless,
				Collapse:  nav.Collapse,
				RailWidth: nav.RailWidth,
			}); clicked != "" {
				a.activePage = clicked
			}

			ui.Row(c).Grow(1)

			if nav.Expanded {
				layout.Divider(c, layout.DividerProps{})
				ui.Column(c).Padding(8, 8).Gap(4).Children(func() {
					display.Text(c, "数据目录", display.TextProps{
						FontSize: 10, Type: display.TextSecondary,
					})
					display.Tag(c, clip(a.dataDir, 28), display.TagProps{
						Size: theme.Small, Variant: display.TagBorderless, Icon: lucide.Folder(),
					})
				})
			}
		})
	})
}

// ---- 页面 ------------------------------------------------------------------

func (a *App) mcpPage(c *ui.Context, tk *theme.Tokens) {
	a.pageHeader(c, tk, "MCP 服务", "本机 mcp.json 里发现的 MCP server,以及自建库里的副本。", lucide.Plug())

	list := a.filterMCP()
	if len(list) == 0 {
		if len(a.servers) == 0 {
			a.emptyState(c, tk, lucide.Plug(), "还没有扫描到 MCP",
				"检查 ~/.adago/mcp.json 是否存在,或用 -data 指定数据目录后重启。")
		} else {
			a.emptyState(c, tk, lucide.Search(), "没有匹配的 MCP",
				fmt.Sprintf("当前搜索 %q 没有命中 %d 个 MCP 中的任何一个;清空搜索框可看全部。",
					a.query, len(a.servers)))
		}
		return
	}

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(6, 12, 16, 12).Gap(6).Children(func() {
			items := make([]display.ListItem, 0, len(list))
			for _, s := range list {
				desc := s.Transport + " · " + clip(endpoint(s), 64)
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
	a.pageHeader(c, tk, "SKILL", "磁盘上的 SKILL.md 与自建库里的副本,含校验结果。", lucide.BookOpen())

	list := a.filterSkills()
	if len(list) == 0 {
		if len(a.skills) == 0 {
			a.emptyState(c, tk, lucide.BookOpen(), "还没有扫描到 SKILL",
				"把 skillRoots 配到设置页,或先用「导入 skill 目录」把现有 skill 收进库。")
		} else {
			a.emptyState(c, tk, lucide.Search(), "没有匹配的 SKILL",
				fmt.Sprintf("当前搜索 %q 没有命中 %d 个 SKILL 中的任何一个;清空搜索框可看全部。",
					a.query, len(a.skills)))
		}
		return
	}

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(6, 12, 16, 12).Gap(6).Children(func() {
			items := make([]display.ListItem, 0, len(list))
			for _, s := range list {
				errs, warns := issueCount(s.Issues)
				extra := "无 issue"
				danger := false
				switch {
				case errs > 0:
					extra = fmt.Sprintf("%d error", errs)
					danger = true
				case warns > 0:
					extra = fmt.Sprintf("%d warn", warns)
				}
				name := s.Name
				if name == "" {
					name = s.ID
				}
				items = append(items, display.ListItem{
					Key:         s.ID,
					Label:       name,
					Description: clip(s.Description, 60),
					Icon:        lucide.BookOpen(),
					Extra:       extra,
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

// pageHeader 是页面顶部的标题条:图标 + 标题 + 一句说明。
func (a *App) pageHeader(c *ui.Context, tk *theme.Tokens, title, desc string, icon *ui.SVG) {
	ui.Row(c).Height(52).PaddingX(14).Gap(8).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).Children(func() {
		ui.Icon(c, icon).FontSize(16).TextColor(tk.Primary)
		ui.Column(c).Gap(1).Children(func() {
			display.Text(c, title, display.TextProps{Strong: true, FontSize: 14})
			display.Text(c, desc, display.TextProps{FontSize: 11, Type: display.TextSecondary, Rows: 1})
		})
	})
}

// emptyState 是"这一页没有数据"的 Lobe Empty。不许白屏。
func (a *App) emptyState(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title, desc string) {
	ui.Column(c).Grow(1).Center().Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        icon,
			Title:       title,
			Description: desc,
		})
	})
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
