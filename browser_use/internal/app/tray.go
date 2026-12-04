package app

// 托盘图标：常驻通知区（Windows）或菜单栏（macOS），提供显示/隐藏窗口、复制 MCP
// 配置与退出。
//
// 窗口关闭仍然是退出应用（与之前一致）；托盘用来把窗口隐藏后继续跑控制服务，
// 再点「Show Window」回来。创建失败只记日志：没有托盘时窗口照常可用。

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"browseruse/internal/config"

	"github.com/egoist/mygo"
)

// mcpConfigSnippet 返回可直接粘进 ada-go `.adago/mcp.json` servers 数组的条目。
//
// browser-use 的 MCP 以 stdio 模式跑（`browser-use mcp`）：不占端口，经由
// runtime.json 复用正在运行的应用；HTTP 模式需要单独启动
// `browser-use mcp --http --port 8766`，托盘不代管它。
func mcpConfigSnippet() string {
	exe, err := os.Executable()
	if err != nil || strings.TrimSpace(exe) == "" {
		exe = "browser-use.exe"
	}
	cfg := map[string]any{
		"id":        "browser_use",
		"transport": "stdio",
		"command":   exe,
		"args":      []string{"mcp"},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(raw) + "\n"
}

// mcpHTTPConfigSnippet 返回 HTTP 模式的条目：先启动
// `browser-use mcp --http --port 8766`，再让客户端连 /mcp。HTTP MCP 默认要求
// Bearer token；若该进程已把 token 写进 mcp-http.json，就把 Authorization
// 一起放进配置，粘贴即可用。
func mcpHTTPConfigSnippet() string {
	cfg := map[string]any{
		"id":        "browser_use",
		"transport": "http",
		"url":       "http://127.0.0.1:8766/mcp",
	}
	if token := mcpHTTPRuntimeToken(); token != "" {
		cfg["headers"] = map[string]string{"Authorization": "Bearer " + token}
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ""
	}
	return string(raw) + "\n"
}

// mcpHTTPRuntimeToken 读取独立 HTTP MCP 进程写下的 token；进程没启动或文件
// 不可读时返回空，配置就只带 URL，由使用者补 token。
func mcpHTTPRuntimeToken() string {
	dir, err := config.Dir()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, "mcp-http.json"))
	if err != nil {
		return ""
	}
	var rt struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &rt); err != nil {
		return ""
	}
	return strings.TrimSpace(rt.Token)
}

// copyMCPConfig 把配置写进剪贴板，并尽力弹一条系统通知确认。
func copyMCPConfig(transport, text, hint string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	if !mygo.NotificationsSupported() {
		return
	}
	note := mygo.NewNotification(mygo.NotificationOptions{
		Title: "browser-use",
		Body:  "已复制 MCP 配置（" + transport + "）。" + hint,
	})
	if err := note.Show(); err != nil {
		log.Printf("browser-use: notification: %v", err)
	}
}

// startTray 在应用就绪后创建托盘图标；失败返回 nil。
func startTray(a *App) *mygo.Tray {
	show := func(*mygo.MenuItem, *mygo.Window) {
		if a.win == nil {
			return
		}
		a.win.Show()
		a.win.Focus()
	}
	hide := func(*mygo.MenuItem, *mygo.Window) {
		if a.win != nil {
			a.win.Hide()
		}
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{Label: "显示窗口", Click: show},
		{Label: "隐藏窗口", Click: hide},
		mygo.Separator(),
		{Label: "复制 MCP 配置（stdio）", Click: func(*mygo.MenuItem, *mygo.Window) {
			copyMCPConfig("stdio", mcpConfigSnippet(), "粘贴到 .adago/mcp.json 的 servers 数组。")
		}},
		{Label: "复制 MCP 配置（HTTP）", Click: func(*mygo.MenuItem, *mygo.Window) {
			hint := "请先启动 browser-use mcp --http --port 8766；默认 token 在 mcp-http.json，使用 --token 时请自行补 Authorization。"
			if mcpHTTPRuntimeToken() != "" {
				hint = "已包含 mcp-http.json 中的 Bearer token。"
			}
			copyMCPConfig("HTTP", mcpHTTPConfigSnippet(), hint)
		}},
		mygo.Separator(),
		{Label: "退出 browser-use", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "browser-use",
		Icon:    trayIconPNG,
		ToolTip: "browser-use",
		Menu:    menu,
	})
	if err != nil {
		log.Printf("browser-use: tray: %v", err)
		return nil
	}
	return tray
}
