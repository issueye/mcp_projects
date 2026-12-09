package mcp

// 本文件是 MCP 提示词模板（prompts/list / prompts/get）：把常见的网页任务
// 写成可参数化的开局，客户端列出模板、填参数取回成一段 messages。模板只讲
// "用哪些工具、按什么顺序"，不执行动作，也不需要浏览器正在运行。

import (
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerPrompts 注册本服务的提示词模板。数量与 README 里的表一致，
// prompts_test.go 会校验。
func registerPrompts(srv *server.MCPServer) {
	registerPrompt(srv, mcpgo.NewPrompt("browser_inspect",
		mcpgo.WithPromptDescription("Open a page and describe it the way an agent must before acting: structure, refs, the API behind it."),
		mcpgo.WithArgument("url", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription(`The page to inspect, e.g. "https://example.com/login".`)),
		mcpgo.WithArgument("goal",
			mcpgo.ArgumentDescription("What the inspection is for; the report ends with the next action.")),
	), browserInspectPrompt)

	registerPrompt(srv, mcpgo.NewPrompt("browser_extract",
		mcpgo.WithPromptDescription("Extract structured fields from a page, preferring the JSON API behind it over scraping the DOM."),
		mcpgo.WithArgument("url", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription("The page that holds the data.")),
		mcpgo.WithArgument("fields", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription(`The fields to return, e.g. "title, price, rating".`)),
	), browserExtractPrompt)
}

// browserInspectPrompt 渲染"先看懂页面"的提示词；url 必填。
func browserInspectPrompt(args map[string]string) string {
	url := strings.TrimSpace(args["url"])
	if url == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Inspect this page before acting on it: ")
	b.WriteString(url)
	b.WriteString("\n")
	if goal := strings.TrimSpace(args["goal"]); goal != "" {
		b.WriteString("Purpose: ")
		b.WriteString(goal)
		b.WriteString("\n")
	}
	b.WriteString(`
1. navigate to the URL with wait_until load; for an SPA follow it with wait for=network or wait for=idle.
2. snapshot to get refs, then address elements by ref (or selector/text as a fallback) — never by guessed coordinates.
3. network to find the JSON API behind the page; prefer it over scraping rendered text.
4. console when something misbehaves.

Report the title and final URL, the main regions, the interactive elements with their refs, and the single next action you would take. Do not click or type yet.`)
	return b.String()
}

// browserExtractPrompt 渲染"抽取字段"的提示词；url 与 fields 都必填。
func browserExtractPrompt(args map[string]string) string {
	url := strings.TrimSpace(args["url"])
	fields := strings.TrimSpace(args["fields"])
	if url == "" || fields == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("Extract these fields from ")
	b.WriteString(url)
	b.WriteString(": ")
	b.WriteString(fields)
	b.WriteString("\n")
	b.WriteString(`
1. navigate, then wait for=selector or wait for=text until the data is on the page.
2. Prefer the JSON behind the page: network filtered by the API path, then read its body.
3. Fall back to snapshot and read when the value only exists in the DOM.

Return one JSON object per row with exactly the requested fields, plus the page URL and the time it was read. Say which source (API or DOM) each row came from, and do not invent values that are missing — leave them null.`)
	return b.String()
}
