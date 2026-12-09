//go:build windows

package mcp

import (
	"strings"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestPrompts 钉住提示词模板：能列出、能取回、必填参数缺失时报错。
// 提示词不需要 App 在运行（纯文本渲染），所以直接用不可达的 base。
func TestPrompts(t *testing.T) {
	c := newInProcessClient(t, New("http://127.0.0.1:1", "", "test"))

	list, err := c.ListPrompts(t.Context(), mcpgo.ListPromptsRequest{})
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	byName := map[string]mcpgo.Prompt{}
	for _, p := range list.Prompts {
		byName[p.Name] = p
	}
	for _, name := range []string{"desktop_task", "desktop_inspect"} {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("prompts/list 缺少 %s（实际 %v）", name, list.Prompts)
		}
		if p.Description == "" {
			t.Fatalf("%s 缺少 description", name)
		}
	}
	if !hasRequiredArg(byName["desktop_task"], "goal") {
		t.Fatalf("desktop_task 应把 goal 标为必填: %+v", byName["desktop_task"].Arguments)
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

	res := get("desktop_task", map[string]string{"goal": "关闭通知", "constraints": "不要动浏览器"})
	text := promptText(t, res)
	for _, want := range []string{"关闭通知", "不要动浏览器", "screen_info", "screenshot", "focus_window"} {
		if !strings.Contains(text, want) {
			t.Fatalf("desktop_task 文本缺少 %q:\n%s", want, text)
		}
	}
	if len(res.Messages) == 0 || res.Messages[0].Role != mcpgo.RoleUser {
		t.Fatalf("提示词应是 user message: %+v", res.Messages)
	}

	// 必填参数缺失：协议错误，不是空提示词。
	req := mcpgo.GetPromptRequest{}
	req.Params.Name = "desktop_task"
	req.Params.Arguments = map[string]string{}
	if _, err := c.GetPrompt(t.Context(), req); err == nil {
		t.Fatal("缺少 goal 时应报错")
	}

	// 全可选参数的模板：空参数也能取回。
	if text := promptText(t, get("desktop_inspect", nil)); !strings.Contains(text, "list_windows") {
		t.Fatalf("desktop_inspect 文本 = %q", text)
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
