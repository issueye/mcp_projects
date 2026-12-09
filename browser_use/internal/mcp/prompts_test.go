package mcp

import (
	"strings"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestPrompts 钉住提示词模板：能列出、能取回、必填参数缺失时报错。
// 提示词是纯文本渲染，不需要启动应用。
func TestPrompts(t *testing.T) {
	svc, _ := newTestService(`{"ok":true,"data":{}}`)
	c := newInProcessClient(t, svc)

	list, err := c.ListPrompts(t.Context(), mcpgo.ListPromptsRequest{})
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	byName := map[string]mcpgo.Prompt{}
	for _, p := range list.Prompts {
		byName[p.Name] = p
	}
	for _, name := range []string{"browser_inspect", "browser_extract"} {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("prompts/list 缺少 %s（实际 %v）", name, list.Prompts)
		}
		if p.Description == "" {
			t.Fatalf("%s 缺少 description", name)
		}
	}
	if !hasRequiredArg(byName["browser_inspect"], "url") || !hasRequiredArg(byName["browser_extract"], "fields") {
		t.Fatalf("必填参数声明不符: inspect=%+v extract=%+v",
			byName["browser_inspect"].Arguments, byName["browser_extract"].Arguments)
	}

	get := func(name string, args map[string]string) *mcpgo.GetPromptResult {
		t.Helper()
		req := mcpgo.GetPromptRequest{}
		req.Params.Name = name
		req.Params.Arguments = args
		res, err := c.GetPrompt(t.Context(), req)
		if err != nil {
			t.Fatalf("GetPrompt(%s): %v", name, err)
		}
		return res
	}

	res := get("browser_inspect", map[string]string{"url": "https://example.com/a", "goal": "找到登录入口"})
	text := promptText(t, res)
	for _, want := range []string{"https://example.com/a", "找到登录入口", "snapshot", "network"} {
		if !strings.Contains(text, want) {
			t.Fatalf("browser_inspect 文本缺少 %q:\n%s", want, text)
		}
	}
	if len(res.Messages) == 0 || res.Messages[0].Role != mcpgo.RoleUser {
		t.Fatalf("提示词应是 user message: %+v", res.Messages)
	}

	// 必填参数缺失：协议错误，而不是空提示词。
	req := mcpgo.GetPromptRequest{}
	req.Params.Name = "browser_extract"
	req.Params.Arguments = map[string]string{"url": "https://example.com"}
	if _, err := c.GetPrompt(t.Context(), req); err == nil {
		t.Fatal("缺少 fields 时应报错")
	}

	if text := promptText(t, get("browser_extract", map[string]string{
		"url": "https://example.com", "fields": "title, price",
	})); !strings.Contains(text, "title, price") {
		t.Fatalf("browser_extract 文本 = %q", text)
	}
}

// hasRequiredArg 报告提示词是否把 name 声明为必填参数。
func hasRequiredArg(p mcpgo.Prompt, name string) bool {
	for _, a := range p.Arguments {
		if a.Name == name && a.Required {
			return true
		}
	}
	return false
}

// promptText 取回提示词的第一条文本内容。
func promptText(t *testing.T, res *mcpgo.GetPromptResult) string {
	t.Helper()
	if len(res.Messages) == 0 {
		t.Fatal("提示词没有 messages")
	}
	content, ok := res.Messages[0].Content.(mcpgo.TextContent)
	if !ok {
		t.Fatalf("提示词内容类型 = %T", res.Messages[0].Content)
	}
	return content.Text
}
