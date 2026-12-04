package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"browseruse/internal/audit"
	"browseruse/internal/browser"
	"browseruse/internal/config"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/overlay"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// browser-use 使用 Lobe UI 画主窗：标题栏（应用标识 · 标签页）、工具栏（导航 ·
// 地址 · 代理状态菜单）、页面视口（站点信息条 + 网页）、状态条，以及代理蒙版与
// 活动面板。所有控件与颜色取自 github.com/lobehub/lobe-mygo。
const (
	titleBarMinHeight = 40
	toolbarHeight     = 42
	statusBarHeight   = 24
	activityWidth     = 320
	tabWidth          = 172
)

func (a *App) view(c *ui.Context) {
	theme.Apply(c)
	tk := theme.TokensOf(c)
	if a.mgr == nil {
		ui.Column(c).Fill().Background(tk.BgLayout)
		return
	}
	a.notifyError(c)
	ui.Column(c).Fill().Background(tk.BgLayout).AlignItems(ui.Stretch).Children(func() {
		a.titleBar(c, tk)
		a.toolbar(c, tk)
		a.page(c, tk)
		if a.showActivity {
			a.activityPanel(c, tk)
		}
		a.statusBar(c, tk)
	})
	feedback.ToastHost(c, feedback.ToastHostProps{Placement: feedback.ToastBottomRight})
}

// notifyError 把最近一次失败以 Lobe Toast 呈现；同一个错误只弹一次。
func (a *App) notifyError(c *ui.Context) {
	if a.lastErr == "" || a.lastErr == a.toastErr {
		return
	}
	a.toastErr = a.lastErr
	feedback.ShowToast(c, feedback.ToastProps{
		Title:       "操作失败",
		Description: a.lastErr,
		Type:        feedback.ToastError,
		Timeout:     6 * time.Second,
	})
}

// ---- 标题栏 ----------------------------------------------------------------

// chromeTop 是标题栏 + 工具栏的总高度：蒙版与活动面板从这条线开始。
func chromeTop(c *ui.Context) float32 {
	h := c.TitleBar().Height
	if h < titleBarMinHeight {
		h = titleBarMinHeight
	}
	return h + toolbarHeight
}

func (a *App) titleBar(c *ui.Context, tk *theme.Tokens) {
	bar := c.TitleBar()
	h := bar.Height
	if h < titleBarMinHeight {
		h = titleBarMinHeight
	}
	tabH := h - 8
	// macOS 的红绿灯在左侧，Windows/Linux 的按钮在右侧：两侧都让出原生控件。
	left := float32(8)
	if bar.Left > 0 {
		left = bar.Left + 8
	}
	ui.Row(c).Height(h).Padding(0, bar.Right+4, 0, left).Gap(8).AlignItems(ui.Center).
		Background(tk.BgLayout).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		DragWindow().Children(func() {
		a.brandMark(c)
		ui.Column(c).Grow(1).FillWidth().AlignSelf(ui.Stretch).AlignItems(ui.Start).ClipX().Children(func() {
			ui.Row(c).Height(h).Gap(4).AlignItems(ui.Center).Children(func() {
				strip := ui.ScrollHorizontal(c).Grow(1).Height(h).Gap(4).
					AlignItems(ui.Center).Scrollbars(false)
				strip.Children(func() {
					for _, info := range a.mgr.Tabs() {
						a.tabItem(c, tk, info, tabH)
					}
				})
				plus := action.ActionIcon(c, lucide.Plus(), action.ActionIconProps{
					Variant:   action.ActionIconBorderless,
					BlockSize: 22,
					GlyphSize: 14,
					Title:     "新建标签页",
				})
				if plus.Clicked() {
					a.openTab("about:blank")
				}
			})
		})
	})
}

// brandMark 是应用标识：图标头像、名称，以及说明它服务代理的 Tag。
func (a *App) brandMark(c *ui.Context) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		display.Avatar(c, "browser-use", display.AvatarProps{
			Size:     22,
			Shape:    display.AvatarSquare,
			Image:    appIcon(),
			Fallback: display.AvatarText,
		})
		display.Text(c, "browser-use", display.TextProps{Strong: true, FontSize: 12})
		display.Tag(c, "AGENT", display.TagProps{
			Size:    theme.Small,
			Variant: display.TagOutlined,
			Color:   display.TagProcessing,
		})
	})
}

func (a *App) tabItem(c *ui.Context, tk *theme.Tokens, info browser.TabInfo, height float32) {
	closed := false
	tab := ui.ButtonBase(c).Label(info.Title).Height(height).Width(tabWidth).Padding(0, 6).Gap(6).
		Radius(tk.BorderRadius).Cursor(ui.CursorPointer).
		Transition(ui.ElementTransition{Duration: 160 * time.Millisecond, Ease: ui.CubicBezier(0.32, 0.72, 0, 1), Colors: true})
	switch {
	case info.Active:
		tab.Background(tk.BgElevated)
		tk.Elevate(tab, theme.BoxShadowTertiary)
	case tab.Hovered():
		tab.Background(tk.FillTertiary)
	}
	tab.Children(func() {
		display.Avatar(c, info.Title, display.AvatarProps{
			Size:       16,
			Fallback:   display.AvatarText,
			Background: tabColor(info.ID),
		})
		title := display.Text(c, info.Title, display.TextProps{FontSize: 12, Strong: info.Active, Rows: 1}).Grow(1)
		if info.Active {
			title.TextColor(tk.Text)
		} else {
			title.TextColor(tk.TextSecondary)
		}
		if info.Loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
		}
		if info.Locked {
			ui.Icon(c, lucide.Lock()).FontSize(11).TextColor(tk.Info)
		}
		if info.Active || tab.Hovered() {
			close := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
				Variant:   action.ActionIconBorderless,
				BlockSize: 18,
				GlyphSize: 9,
				Title:     "关闭标签页",
			})
			if close.Clicked() {
				closed = true
			}
		}
		if info.Active {
			ui.Box(c).Absolute().Bottom(1).Left(8).Right(8).Height(2).Radius(1).
				Background(tk.Primary).IgnoreInput(true)
		}
	})
	if closed {
		a.closeTab(info.ID)
		return
	}
	if tab.Clicked() {
		if err := a.mgr.Activate(info.ID); err == nil {
			a.addressAuto = true
		}
	}
}

var tabPalette = []ui.Color{
	ui.Hex("#383838"),
	ui.Hex("#7858F9"),
	ui.Hex("#F88C13"),
	ui.Hex("#0A7C6B"),
	ui.Hex("#3A63C8"),
	ui.Hex("#B5487A"),
}

func tabColor(id string) ui.Color {
	h := 0
	for _, r := range id {
		h = (h*31 + int(r)) & 0x7fffffff
	}
	return tabPalette[h%len(tabPalette)]
}

// ---- 工具栏 ----------------------------------------------------------------

func (a *App) toolbar(c *ui.Context, tk *theme.Tokens) {
	active := a.mgr.Active()
	canBack, canForward, loading := false, false, false
	masked := false
	if active != nil {
		canBack = active.Page.CanGoBack()
		canForward = active.Page.CanGoForward()
		loading = active.Page.IsLoading()
		masked = a.mgr.Masked(active.ID)
	}
	ui.Row(c).Height(toolbarHeight).PaddingX(8).Gap(6).AlignItems(ui.Center).
		Background(tk.BgContainer).BorderWidth(0, 0, 1, 0).BorderColor(tk.BorderSecondary).
		Children(func() {
			a.navGroup(c, tk, canBack, canForward, loading, masked)
			a.addressBar(c, tk, active, masked, loading)
			a.agentChip(c, tk, a.mgr.State())
		})
}

// navGroup 是后退 / 前进 / 刷新（加载中为停止）的分组图标按钮。高度与地址栏、
// 代理胶囊统一为 30，三者的上下边缘才对得齐。
func (a *App) navGroup(c *ui.Context, tk *theme.Tokens, canBack, canForward, loading, masked bool) {
	type navItem struct {
		key      string
		icon     *ui.SVG
		label    string
		disabled bool
	}
	items := []navItem{
		{key: "back", icon: lucide.ChevronLeft(), label: "后退", disabled: !canBack || masked},
		{key: "forward", icon: lucide.ChevronRight(), label: "前进", disabled: !canForward || masked},
	}
	if loading {
		items = append(items, navItem{key: "stop", icon: lucide.Square(), label: "停止", disabled: masked})
	} else {
		items = append(items, navItem{key: "reload", icon: lucide.RotateCw(), label: "刷新", disabled: masked})
	}
	chosen := ""
	group := ui.Row(c).Height(30).Padding(3).Radius(tk.BorderRadiusSM).
		Background(tk.FillTertiary).AlignItems(ui.Center).AlignSelf(ui.Center)
	group.Children(func() {
		for _, it := range items {
			btn := action.ActionIcon(c.Key(it.key), it.icon, action.ActionIconProps{
				Variant: action.ActionIconBorderless,
				Size:    theme.Small,
				Title:   it.label,
			})
			if it.disabled {
				btn.Disabled(true).Cursor(ui.CursorDefault)
			}
			if btn.Clicked() {
				chosen = it.key
			}
		}
	})
	switch chosen {
	case "back":
		a.history("back")
	case "forward":
		a.history("forward")
	case "reload":
		a.history("reload")
	case "stop":
		if active := a.mgr.Active(); active != nil {
			go func(id string) {
				_, _ = a.mgr.Navigate(context.Background(), id, "ui", "stop", "", browser.NavigateOptions{WaitUntil: "none", Human: true})
			}(active.ID)
		}
	}
}

// addressBar 是 Lobe Input 外观的地址输入：锁标记连接安全，右侧是加载指示与前往键。
func (a *App) addressBar(c *ui.Context, tk *theme.Tokens, active *browser.Tab, masked, loading bool) {
	noTab := active == nil
	if noTab {
		a.address = ""
	}
	raw := a.address
	if a.addressAuto && active != nil {
		a.address = active.URL()
		raw = a.address
	}
	secure := strings.HasPrefix(strings.ToLower(raw), "https://")
	var input ui.Element
	bar := ui.Row(c).Grow(1).Height(30).PaddingX(8).Gap(6).Radius(tk.BorderRadiusSM).
		AlignItems(ui.Center).Background(tk.BgContainer).Border(1, tk.BorderSecondary).
		Transition(ui.ElementTransition{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Colors: true, Shadows: true})
	bar.Children(func() {
		icon := lucide.Globe()
		color := tk.TextTertiary
		if secure {
			icon, color = lucide.Lock(), tk.Info
		}
		ui.Icon(c, icon).FontSize(13).TextColor(color)
		placeholder := "输入网址或搜索…"
		if noTab {
			placeholder = "没有活动标签页"
		}
		input = ui.TextInputBase(c, &a.address).Grow(1).FontSize(13).FocusRing(false).
			TextColor(tk.Text).Placeholder(placeholder).PlaceholderColor(tk.TextPlaceholder).
			Disabled(masked || noTab)
		if input.Changed() {
			a.addressAuto = false
		}
		if input.Submitted() {
			a.navigate(a.address)
		}
		if loading {
			feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
		}
		open := action.ActionIcon(c, lucide.ArrowRight(), action.ActionIconProps{
			Variant:   action.ActionIconBorderless,
			BlockSize: 20,
			GlyphSize: 12,
			Title:     "前往",
		})
		if masked || noTab {
			open.Cursor(ui.CursorDefault)
		} else if open.Clicked() {
			a.navigate(a.address)
		}
	})
	if input.Focused() {
		bar.Border(1, tk.Primary).Shadow(0, 0, 0, 2, tk.PrimaryBg)
	}
}

// agentChip 回答「谁在操作这个浏览器」，并给出接管 / 暂停 / 恢复的菜单。
func (a *App) agentChip(c *ui.Context, tk *theme.Tokens, cs browser.ControlState) {
	label, status := "代理空闲", feedback.BadgeDefault
	textType := display.TextSecondary
	switch cs.State {
	case "agent":
		label, status, textType = "代理工作中", feedback.BadgeProcessing, display.TextInfo
	case "user":
		label, status, textType = "你已接管", feedback.BadgeWarning, display.TextWarning
	case "paused":
		label, status, textType = "已暂停", feedback.BadgeWarning, display.TextWarning
	}
	activity := "打开活动"
	if a.showActivity {
		activity = "收起活动"
	}
	items := []overlay.MenuItem{
		{Key: "takeover", Label: "接管页面", Icon: lucide.Hand(), Disabled: cs.State == "user" || cs.State == "idle"},
		{Key: "pause", Label: "暂停代理", Icon: lucide.Pause(), Disabled: cs.State == "paused" || cs.State == "idle"},
		{Key: "resume", Label: "恢复代理", Icon: lucide.Play(), Disabled: cs.State == "agent" || cs.State == "idle"},
		{Divider: true},
		{Key: "activity", Label: activity, Icon: lucide.Activity()},
	}
	switch overlay.DropdownMenu(c, &a.controlMenu, overlay.DropdownMenuProps{Items: items}, func(trigger ui.Element) {
		action.StyleButton(c, trigger, "", action.ButtonProps{Variant: action.Text, Size: theme.Small})
		trigger.Height(30).PaddingX(8).Gap(5).Radius(tk.BorderRadiusSM).AlignItems(ui.Center).Children(func() {
			feedback.Badge(c, feedback.BadgeProps{Status: status}, nil).AlignSelf(ui.Center)
			display.Text(c, label, display.TextProps{FontSize: 11, Type: textType})
			ui.Icon(c, lucide.ChevronDown()).FontSize(12).TextColor(tk.TextTertiary)
		})
	}) {
	case "takeover":
		a.takeOver()
	case "pause":
		a.pause()
	case "resume":
		a.resume()
	case "activity":
		a.showActivity = !a.showActivity
	}
}

// ---- 页面 ------------------------------------------------------------------

func (a *App) page(c *ui.Context, tk *theme.Tokens) {
	active := a.mgr.Active()
	if active == nil {
		a.emptyState(c)
		return
	}
	ui.Row(c).Grow(1).Background(tk.BgLayout).Children(func() {
		ui.Column(c).Fill().Padding(6, 6, 0, 6).Gap(4).Children(func() {
			a.viewportMeta(c, tk, active)
			ui.Box(c).Grow(1).Radius(tk.BorderRadius).Background(tk.BgContainer).
				Border(1, tk.BorderSecondary).Children(func() {
				ui.WebView(c, active.View).Fill()
			})
		})
	})
	masked := a.mgr.Masked(active.ID)
	if masked && !a.wasMasked {
		a.maskFocus = true
	}
	a.wasMasked = masked
	if masked {
		a.mask(c, tk, active)
	}
}

// viewportMeta 是网页上方 24px 的站点条：标签、结构、站点策略与连接安全。
func (a *App) viewportMeta(c *ui.Context, tk *theme.Tokens, active *browser.Tab) {
	info := active.Info(true)
	ui.Row(c).Height(24).PaddingX(2).Gap(6).AlignItems(ui.Center).Children(func() {
		display.Tag(c, strings.ToUpper(info.ID), display.TagProps{
			Size:    theme.Small,
			Variant: display.TagOutlined,
			Icon:    lucide.PanelTop(),
		})
		display.Text(c, "主标签", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		layout.Divider(c, layout.DividerProps{Vertical: true})
		display.Text(c, "文档树", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		display.Text(c, "站点策略 · 允许", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		ui.Row(c).Grow(1)
		a.proxyTag(c, tk)
		if strings.HasPrefix(strings.ToLower(info.URL), "https://") {
			display.Tag(c, "HTTPS · 受信任", display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Color: display.TagSuccess, Icon: lucide.Lock(),
			})
		} else {
			display.Tag(c, "连接未加密", display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Color: display.TagWarning, Icon: lucide.LockOpen(),
			})
		}
	})
}

// proxyTag 在站点条右侧示意当前代理模式；系统代理是默认值，不占位置。
func (a *App) proxyTag(c *ui.Context, tk *theme.Tokens) {
	p := a.cfg.Proxy
	if p.Mode == config.ProxySystem {
		return
	}
	label, color := "直连", display.TagColor("")
	details := "直连，不使用代理"
	if p.Mode == config.ProxyManual {
		label, color = "代理", display.TagInfo
		details = "代理：" + p.DisplayServer()
		if applied, applyErr := config.ProxyApplyState(); applyErr != "" {
			label, color = "代理异常", display.TagError
			details += " · " + applyErr
		} else if !applied {
			label, color = "代理待重启", display.TagWarning
			details += " · 重启后生效"
		}
		if bypass := p.BypassList(); bypass != "" {
			details += " · 绕过 " + bypass
		}
	}
	tag := display.Tag(c, label, display.TagProps{
		Size: theme.Small, Variant: display.TagBorderless, Color: color, Icon: lucide.Network(),
	})
	overlay.Tooltip(c, tag, details, overlay.TooltipProps{})
}

// emptyState 是没有标签页时的 Lobe Empty：一句解释与两个入口。
func (a *App) emptyState(c *ui.Context) {
	col := ui.Column(c).Grow(1).Center()
	if a.showActivity {
		col.Padding(0, activityWidth, 0, 0)
	}
	col.Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.Globe(),
			Title:       "还没有打开任何页面",
			Description: "打开一个网址，或把任务交给代理；每个标签页都有独立的页面与审计记录。",
			Action: func() {
				ui.Row(c).Gap(6).Children(func() {
					if action.Button(c, "新建标签页", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
						a.openTab("about:blank")
					}
					if action.Button(c, "让代理开始", action.ButtonProps{Size: theme.Small}).Clicked() {
						a.openTab(a.cfg.Agent.DefaultURL)
					}
				})
			},
		})
	})
}

// ---- 蒙版 ------------------------------------------------------------------

func (a *App) mask(c *ui.Context, tk *theme.Tokens, tab *browser.Tab) {
	dim := float32(a.cfg.Control.Dim) / 255
	if dim <= 0 {
		dim = 0.18
	}
	overlayBox := ui.Column(c).Absolute().Top(chromeTop(c)).Left(0).Right(a.rightInset()).Bottom(statusBarHeight).
		Background(ui.RGBA(0, 0, 0, dim)).Cursor(ui.CursorNotAllowed)
	if a.maskFocus {
		overlayBox.Focusable().Focus()
		a.maskFocus = false
	}
	overlayBox.Children(func() {
		// 顶部：代理操作卡
		ui.Row(c).Absolute().Top(12).Left(0).Right(0).Justify(ui.Center).Children(func() {
			card := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined, Shadow: true}).
				Row().Padding(10).Gap(10).AlignItems(ui.Center).Cursor(ui.CursorDefault)
			card.Children(func() {
				display.Avatar(c, "browser-use", display.AvatarProps{
					Size: 32, Shape: display.AvatarSquare, Image: appIcon(), Fallback: display.AvatarText,
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						display.Text(c, "代理正在操作", display.TextProps{Strong: true, FontSize: 14})
						feedback.Spin(c, feedback.SpinProps{Variant: feedback.SpinNetwork, CustomSize: 14}, nil)
						display.Tag(c, strings.ToUpper(tab.ID), display.TagProps{
							Size: theme.Small, Variant: display.TagFilled, Color: display.TagInfo,
						})
					})
					act := tab.LastAction()
					if act == "" {
						act = "准备中"
					}
					display.Text(c, "页面输入已锁定 · "+clip(act, 44), display.TextProps{FontSize: 11, Type: display.TextSecondary})
				})
				ui.Row(c).Width(6)
				if action.Button(c, "接管", action.ButtonProps{Variant: action.Primary, Size: theme.Small}).Clicked() {
					a.takeOver()
				}
				if action.Button(c, "暂停", action.ButtonProps{Size: theme.Small}).Clicked() {
					a.pause()
				}
			})
		})
		// 底部：接管提示
		ui.Row(c).Absolute().Bottom(12).Left(0).Right(0).Justify(ui.Center).Children(func() {
			hint := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined}).Row().Height(26).
				PaddingX(10).Gap(5).AlignItems(ui.Center).Cursor(ui.CursorDefault)
			hint.Children(func() {
				ui.Icon(c, lucide.Lock()).FontSize(11).TextColor(tk.TextTertiary)
				display.Text(c, "点击「接管」后即可操作页面", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			})
		})
		// 右下：最近动作流水（代理在场的证据）；活动面板打开时不重复显示。
		if a.srv != nil && !a.showActivity {
			entries := a.srv.Activity()
			if n := len(entries); n > 0 {
				start := n - 3
				if start < 0 {
					start = 0
				}
				panel := layout.Block(c, layout.BlockProps{Variant: layout.BlockOutlined, Shadow: true}).
					Absolute().Bottom(12).Right(12).Width(220).Padding(10).Gap(5).Cursor(ui.CursorDefault)
				panel.Children(func() {
					display.Text(c, "最近动作", display.TextProps{FontSize: 10, Type: display.TextSecondary})
					for i := n - 1; i >= start; i-- {
						e := entries[i]
						ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, activityIcon(e)).FontSize(11).TextColor(activityColor(tk, e))
							display.Text(c, e.Tool, display.TextProps{FontSize: 11, Code: true, Rows: 1}).Grow(1)
							display.Text(c, fmt.Sprintf("%dms", e.MS), display.TextProps{FontSize: 10, Code: true, Type: display.TextSecondary})
						})
					}
				})
			}
		}
	})
}

// ---- 状态条 ----------------------------------------------------------------

func (a *App) statusBar(c *ui.Context, tk *theme.Tokens) {
	cs := a.mgr.State()
	state, status := "代理空闲", feedback.BadgeDefault
	textType := display.TextSecondary
	switch cs.State {
	case "agent":
		state, status = "代理工作中", feedback.BadgeProcessing
		textType = display.TextInfo
	case "user":
		state, status, textType = "你已接管", feedback.BadgeWarning, display.TextWarning
	case "paused":
		state, status, textType = "已暂停", feedback.BadgeWarning, display.TextWarning
	}
	ui.Row(c).Height(statusBarHeight).PaddingX(8).Gap(6).AlignItems(ui.Center).
		Background(tk.BgContainer).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).
		Children(func() {
			display.Tag(c, fmt.Sprintf("%d 个标签页", len(a.mgr.Tabs())), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Icon: lucide.PanelsTopLeft(),
			})
			layout.Divider(c, layout.DividerProps{Vertical: true})
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				feedback.Badge(c, feedback.BadgeProps{Status: status}, nil).AlignSelf(ui.Center)
				display.Text(c, state, display.TextProps{FontSize: 11, Type: textType})
			})
			if a.srv != nil {
				display.Text(c, fmt.Sprintf(":%d", a.srv.Port()), display.TextProps{FontSize: 10, Code: true, Type: display.TextSecondary})
			}
			if a.lastErr != "" {
				layout.Divider(c, layout.DividerProps{Vertical: true})
				display.Text(c, clip(a.lastErr, 64), display.TextProps{FontSize: 10, Type: display.TextDanger, Rows: 1})
			}
			ui.Row(c).Grow(1)
			if active := a.mgr.Active(); active != nil {
				display.Text(c, clip(active.URL(), 96), display.TextProps{
					FontSize: 10, Code: true, Type: display.TextSecondary, Rows: 1,
				})
			}
			if cs.State == "user" || cs.State == "paused" {
				if action.Button(c, "恢复代理", action.ButtonProps{Variant: action.Text, Size: theme.Small}).Clicked() {
					a.resume()
				}
			}
			label := "活动"
			if a.showActivity {
				label = "收起"
			}
			toggle := action.StyleButton(c, ui.ButtonBase(c), "", action.ButtonProps{Variant: action.Text, Size: theme.Small})
			toggle.PaddingX(6).Gap(4)
			toggle.Children(func() {
				ui.Icon(c, lucide.Activity()).FontSize(13).TextColor(tk.TextSecondary)
				display.Text(c, label, display.TextProps{FontSize: 11})
				if a.srv != nil {
					if n := len(a.srv.Activity()); n > 0 {
						display.Text(c, fmt.Sprintf("%d", n), display.TextProps{FontSize: 10, Code: true, Type: display.TextSecondary})
					}
				}
			})
			if toggle.Clicked() {
				a.showActivity = !a.showActivity
			}
		})
}

// ---- 活动面板 --------------------------------------------------------------

func (a *App) activityPanel(c *ui.Context, tk *theme.Tokens) {
	if a.srv == nil {
		return
	}
	entries := a.srv.Activity()
	panel := ui.Column(c).Absolute().Top(chromeTop(c)).Right(0).Bottom(statusBarHeight).Width(activityWidth).
		Background(tk.BgElevated).BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary).
		Shadow(-10, 0, 28, 0, ui.RGBA(0, 0, 0, 0.12))
	panel.Children(func() {
		ui.Row(c).Height(44).PaddingX(12).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.Activity()).FontSize(15).TextColor(tk.Primary)
			display.Text(c, "活动", display.TextProps{Strong: true, FontSize: 13})
			display.Tag(c, fmt.Sprintf("%d", len(entries)), display.TagProps{Size: theme.Small})
			ui.Row(c).Grow(1)
			close := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
				Variant: action.ActionIconBorderless, BlockSize: 22, GlyphSize: 13, Title: "关闭",
			})
			if close.Clicked() {
				a.showActivity = false
			}
		})
		layout.Divider(c, layout.DividerProps{})
		if len(entries) == 0 {
			ui.Column(c).Grow(1).Center().Children(func() {
				display.Empty(c, display.EmptyProps{
					Icon:        lucide.Activity(),
					Title:       "暂无调用",
					Description: "代理的每次工具调用都会记录在这里。",
				})
			})
			return
		}
		area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
			ui.Column(c).PaddingX(4).PaddingY(2).Children(func() {
				display.List(c, display.ListProps{
					Items:   activityItems(entries),
					Variant: display.ListBorderless,
					Compact: true,
				})
			})
		})
		area.Grow(1).FillWidth()
		layout.Divider(c, layout.DividerProps{})
		ui.Column(c).Padding(8, 12).Gap(5).Children(func() {
			ok := 0
			for _, e := range entries {
				if e.OK {
					ok++
				}
			}
			percent := float32(0)
			if len(entries) > 0 {
				percent = 100 * float32(ok) / float32(len(entries))
			}
			feedback.Progress(c, percent, feedback.ProgressProps{
				Type: feedback.ProgressLine, Variant: feedback.ProgressInset,
				Size: theme.Small, Color: tk.Success,
			})
			display.Text(c, fmt.Sprintf("%d 次调用 · 成功 %d · 失败 %d", len(entries), ok, len(entries)-ok),
				display.TextProps{FontSize: 10, Code: true, Type: display.TextSecondary})
		})
	})
}

func activityItems(entries []audit.Entry) []display.ListItem {
	items := make([]display.ListItem, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		detail := e.URL
		if !e.OK && e.Code != "" {
			detail = e.Code
		}
		if e.Tab != "" {
			detail = e.Tab + " · " + detail
		}
		items = append(items, display.ListItem{
			Key:         fmt.Sprintf("%d", i),
			Label:       e.Tool,
			Description: clip(detail, 46),
			Icon:        activityIcon(e),
			Extra:       humanMS(e.MS),
			Danger:      !e.OK,
		})
	}
	return items
}

func activityIcon(e audit.Entry) *ui.SVG {
	if !e.OK {
		return lucide.CircleX()
	}
	if e.MS >= 1000 {
		return lucide.Clock()
	}
	return lucide.CircleCheck()
}

func activityColor(tk *theme.Tokens, e audit.Entry) ui.Color {
	if !e.OK {
		return tk.Error
	}
	if e.MS >= 1000 {
		return tk.Warning
	}
	return tk.Success
}

func humanMS(ms int64) string {
	if ms >= 1000 {
		return time.Duration(ms * int64(time.Millisecond)).Round(10 * time.Millisecond).String()
	}
	return fmt.Sprintf("%dms", ms)
}

// ---- helpers ---------------------------------------------------------------

// rightInset 是活动面板占用的宽度：蒙版与空状态让出这块，避免被面板压住。
func (a *App) rightInset() float32 {
	if a.showActivity {
		return activityWidth
	}
	return 0
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
