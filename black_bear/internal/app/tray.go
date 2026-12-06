package app

// 托盘图标与窗口显隐。图标用 b.ear 的 app icon（32×32 PNG），随二进制嵌入，
// 不依赖运行时 assets 目录。点 X 默认隐藏到托盘；退出走托盘菜单。

import (
	_ "embed"

	"github.com/egoist/mygo"
)

//go:embed trayicon.png
var trayIconPNG []byte

// startTray 在应用 ready、主窗口创建后调用；必须在主线程。
func (a *App) startTray() {
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    "tray-show",
			Label: "显示窗口",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() },
		},
		{
			ID:    "tray-hide",
			Label: "隐藏窗口",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.hideWindow() },
		},
		mygo.Separator(),
		{
			ID:    "tray-quit",
			Label: "退出 black_bear",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.quitFromTray() },
		},
	})

	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "black_bear-main",
		Icon:    trayIconPNG,
		ToolTip: "black_bear · MCP & SKILL 管理台",
		Menu:    menu,
	})
	if err != nil {
		// 托盘失败不阻止主窗口；没有 tray 时关闭窗口仍会正常退出。
		a.lastErr = "创建托盘图标失败: " + err.Error()
		return
	}
	a.tray = tray
}

// showWindow 从托盘恢复窗口；最小化时先 Restore。
func (a *App) showWindow() {
	if a.win == nil {
		return
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	a.win.Focus()
}

// hideWindow 隐藏到托盘，不退出进程。
func (a *App) hideWindow() {
	if a.win != nil {
		a.win.Hide()
	}
}

// quitFromTray 是唯一主动退出路径：销毁托盘后正常退出。
func (a *App) quitFromTray() {
	a.quitting = true
	if a.tray != nil {
		a.tray.Destroy()
		a.tray = nil
	}
	mygo.App.Quit()
}
