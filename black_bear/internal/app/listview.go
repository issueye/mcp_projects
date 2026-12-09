package app

// 本文件是 black_bear 自己的列表行。
//
// 为什么不直接用 lobe-mygo 的 display.List：ListProps / ListItem 没有
// ContextMenu 字段（本模块锁的 v0.0.0-20261116124832 与最新
// v0.0.0-20261204063053 都没有），而 MyGo 只有 Table 的 CellMenu/HeaderMenu；
// 列表行要挂右键菜单，就只能按 display.List(Outlined、Compact) 的同一套 Token
// 复刻一行：ButtonBase + 图标 + 标题/描述 + 行尾文字，鼠标悬停、选中、禁用
// 的取色与 list.go 保持一致。这样右键落在行上时，行自己的菜单胜出；落在
// 空白处时，页面级菜单接手。

import (
	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// rowSpec 是一行列表项。Menu 为 nil 时该行没有右键菜单。
type rowSpec struct {
	Key         string
	Label       string
	Description string
	Extra       string
	Icon        *ui.SVG
	Danger      bool
	Disabled    bool
	Menu        func(m *ui.Menu)
}

// listView 画一组列表行，返回本帧被点击行的 Key（没有点击时为空）。
//
// 外观对齐 display.List 的 ListOutlined + Compact：外层 4px 内边距、1px 描边、
// 行高 32、行内 8px 左右内边距、图标与文字间距 12。active 是当前选中行的 Key。
func (a *App) listView(c *ui.Context, tk *theme.Tokens, rows []rowSpec, active string) string {
	clicked := ""

	ui.Column(c).Padding(4).Gap(2).Radius(tk.BorderRadiusLG).
		Border(1, tk.BorderSecondary).AlignSelf(ui.Stretch).Children(func() {
		for _, r := range rows {
			r := r
			row := ui.ButtonBase(c).Key("row:" + r.Key).Label(r.Label).Disabled(r.Disabled).
				Row().Gap(12).AlignItems(ui.Center).Justify(ui.Start).
				MinHeight(32).PaddingY(6).PaddingX(8).Radius(tk.BorderRadius).
				FontSize(14).AlignSelf(ui.Stretch)

			fg := tk.TextSecondary
			switch {
			case r.Disabled:
				row.Opacity(0.45).Cursor(ui.CursorNotAllowed)
			case r.Key == active:
				fg = tk.Text
				row.Background(tk.FillSecondary).Cursor(ui.CursorPointer)
			case row.Hovered():
				fg = tk.Text
				row.Background(tk.FillTertiary).Cursor(ui.CursorPointer)
			default:
				row.Cursor(ui.CursorPointer)
			}
			if r.Danger {
				fg = tk.Error
			}
			row.TextColor(fg)

			// 菜单挂在行上，而不是整张列表上：右键点在行内任意位置都能落到
			// 这一条的菜单（行内文字没有自己的菜单）。
			if r.Menu != nil && !r.Disabled {
				row.ContextMenu(r.Menu)
			}

			row.Children(func() {
				if r.Icon != nil {
					ui.Row(c).Shrink(0).Children(func() {
						ui.Icon(c, r.Icon).FontSize(16)
					})
				}
				text := ui.Column(c).Gap(1).Grow(1).Basis(0).MinWidth(0)
				text.Children(func() {
					label := ui.Text(c, r.Label).SingleLine()
					if r.Key == active {
						label.FontWeight(500)
					}
					if r.Description != "" {
						ui.Text(c, r.Description).SingleLine().FontSize(12).
							LineHeight(1.4).TextColor(tk.TextDescription)
					}
				})
				if r.Extra != "" {
					ui.Text(c, r.Extra).FontSize(12).TextColor(tk.TextDescription).Shrink(0)
				}
			})

			if row.Clicked() {
				clicked = r.Key
			}
		}
	})

	return clicked
}
