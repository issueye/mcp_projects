//go:build windows

package mcp

// 本文件是 MCP 提示词模板（prompts/list / prompts/get）：把常见桌面任务写成
// 可参数化的开局，客户端列出模板、填参数取回成一段 messages。模板只讲"用哪些
// 工具、按什么顺序"，不执行任何动作，也不需要 App 正在运行。

import (
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerPrompts 注册本服务的提示词模板。数量与 docs 里的工具/提示词表一致，
// prompts_test.go 会校验。
func registerPrompts(srv *server.MCPServer) {
	registerPrompt(srv, mcpgo.NewPrompt("desktop_task",
		mcpgo.WithPromptDescription("Drive the desktop toward a goal: look first, act in physical pixels, verify after every step."),
		mcpgo.WithArgument("goal", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription(`What to accomplish, e.g. "turn off notifications in Settings".`)),
		mcpgo.WithArgument("constraints",
			mcpgo.ArgumentDescription(`Anything not to touch, e.g. "leave the browser tabs alone".`)),
	), desktopTaskPrompt)

	registerPrompt(srv, mcpgo.NewPrompt("desktop_inspect",
		mcpgo.WithPromptDescription("Describe the desktop — displays, windows, clickable rectangles — without changing anything."),
		mcpgo.WithArgument("window",
			mcpgo.ArgumentDescription("Only report on this window (handle or title) instead of the whole desktop.")),
	), desktopInspectPrompt)
}

// desktopTaskPrompt 渲染"按目标操作桌面"的提示词；goal 必填。
func desktopTaskPrompt(args map[string]string) string {
	goal := strings.TrimSpace(args["goal"])
	if goal == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Goal: ")
	b.WriteString(goal)
	b.WriteString("\n")
	if c := strings.TrimSpace(args["constraints"]); c != "" {
		b.WriteString("Constraints: ")
		b.WriteString(c)
		b.WriteString("\n")
	}
	b.WriteString(`
Work in physical pixels of the desktop — the coordinates screenshots report:
1. Call screen_info for the displays, the pointer and the focused window.
2. Call screenshot with grid=100 (or a region) and read the coordinates off the image.
3. Call focus_window before typing into a window that is not focused.
4. After each step take a screenshot again; the mask and the HUD show the same coordinates.
5. Use wait for animations, and batch only steps that do not depend on each other.

Never invent coordinates. If a target is not visible, scroll or re-screenshot first; if an action is refused, check pause/read-only mode before retrying.`)
	return b.String()
}

// desktopInspectPrompt 渲染"只读观察桌面"的提示词；全部参数可选。
func desktopInspectPrompt(args map[string]string) string {
	var b strings.Builder
	b.WriteString("Describe the desktop without changing it.\n")
	if w := strings.TrimSpace(args["window"]); w != "" {
		b.WriteString("Focus the report on this window: ")
		b.WriteString(w)
		b.WriteString("\n")
	}
	b.WriteString(`
1. Call screen_info for the displays, the pointer and the focused window.
2. Call list_windows for the open windows and their rectangles.
3. Call screenshot with the grid on for the area that matters.

Report the displays, the focused window, the physical-pixel rectangles of the controls that matter, and the coordinates an agent would click. Do not click or type; read-only calls only.`)
	return b.String()
}
