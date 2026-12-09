package mcp

import (
	"strings"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// TestPrompts 钉住提示词模板：能列出、能取回、必填参数缺失时报错。
// 提示词是纯文本渲染，不读写记忆库。
func TestPrompts(t *testing.T) {
	c := newTestSession(t)

	list, err := c.ListPrompts(t.Context(), mcpgo.ListPromptsRequest{})
	if err != nil {
		t.Fatalf("ListPrompts: %v", err)
	}
	byName := map[string]mcpgo.Prompt{}
	for _, p := range list.Prompts {
		byName[p.Name] = p
	}
	for _, name := range []string{"memory_recall", "memory_capture"} {
		p, ok := byName[name]
		if !ok {
			t.Fatalf("prompts/list 缺少 %s（实际 %v）", name, list.Prompts)
		}
		if p.Description == "" {
			t.Fatalf("%s 缺少 description", name)
		}
	}
	if !hasRequiredArg(byName["memory_recall"], "question") || !hasRequiredArg(byName["memory_capture"], "topic") {
		t.Fatalf("必填参数声明不符: recall=%+v capture=%+v",
			byName["memory_recall"].Arguments, byName["memory_capture"].Arguments)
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

	res := get("memory_recall", map[string]string{"question": "用户喜欢什么构建命令", "scope": "build"})
	text := promptText(t, res)
	for _, want := range []string{"用户喜欢什么构建命令", "scope = build", "memory_search", "memory_get"} {
		if !strings.Contains(text, want) {
			t.Fatalf("memory_recall 文本缺少 %q:\n%s", want, text)
		}
	}
	if len(res.Messages) == 0 || res.Messages[0].Role != mcpgo.RoleUser {
		t.Fatalf("提示词应是 user message: %+v", res.Messages)
	}

	// 必填参数缺失：协议错误，而不是空提示词。
	req := mcpgo.GetPromptRequest{}
	req.Params.Name = "memory_capture"
	req.Params.Arguments = map[string]string{}
	if _, err := c.GetPrompt(t.Context(), req); err == nil {
		t.Fatal("缺少 topic 时应报错")
	}

	if text := promptText(t, get("memory_capture", map[string]string{"topic": "构建习惯"})); !strings.Contains(text, "memory_store") {
		t.Fatalf("memory_capture 文本 = %q", text)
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
