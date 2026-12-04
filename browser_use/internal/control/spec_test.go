package control

import (
	"context"
	"encoding/json"
	"testing"

	"browseruse/internal/browser"
)

// TestToolSpecs 钉工具表的不变量：名字唯一、schema 是合法 JSON、工具名集合与表同步。
// 异步任务（/v1/calls）与 MCP tools/list 都按这份表校验，漏一条就是协议缺口。
func TestToolSpecs(t *testing.T) {
	seen := make(map[string]bool, len(Tools))
	for _, spec := range Tools {
		if spec.Name == "" {
			t.Fatal("工具名不能为空")
		}
		if seen[spec.Name] {
			t.Fatalf("工具名重复：%s", spec.Name)
		}
		seen[spec.Name] = true
		if !json.Valid(spec.Schema) {
			t.Fatalf("%s 的 inputSchema 不是合法 JSON", spec.Name)
		}
		if spec.Description == "" {
			t.Fatalf("%s 缺少描述", spec.Name)
		}
		if !toolNameSet[spec.Name] {
			t.Fatalf("toolNameSet 缺少 %s", spec.Name)
		}
	}
}

// TestToolAnnotations 钉 MCP 风险标注表：每个工具都必须有标题与明确的语义，
// 只读与破坏性不能同时为真，表里也不能出现工具表之外的名字。
func TestToolAnnotations(t *testing.T) {
	for _, spec := range Tools {
		ann, ok := ToolAnnotationsFor(spec.Name)
		if !ok {
			t.Fatalf("%s 缺少 MCP annotations", spec.Name)
		}
		if ann.Title == "" {
			t.Fatalf("%s 缺少 annotations title", spec.Name)
		}
		if ann.ReadOnly && ann.Destructive {
			t.Fatalf("%s 不能同时只读和破坏性", spec.Name)
		}
	}
	for name := range toolAnnotations {
		if !toolNameSet[name] {
			t.Fatalf("annotations 含有未知工具 %s", name)
		}
	}
	for _, name := range []string{"status", "snapshot", "read", "network", "console", "screenshot", "wait", "events", "proxy"} {
		if ann, _ := ToolAnnotationsFor(name); !ann.ReadOnly {
			t.Fatalf("%s 应为只读", name)
		}
	}
	for _, name := range []string{"click", "type", "files", "cookies", "storage", "script", "eval", "drag"} {
		if ann, _ := ToolAnnotationsFor(name); ann.ReadOnly || !ann.Destructive {
			t.Fatalf("%s 应为破坏性写工具", name)
		}
	}
}

// TestEventsToolSpec 钉 events 工具的形状：可选 after/kinds/timeout_ms，无必填参数。
func TestEventsToolSpec(t *testing.T) {
	var spec *ToolSpec
	for i := range Tools {
		if Tools[i].Name == "events" {
			spec = &Tools[i]
			break
		}
	}
	if spec == nil {
		t.Fatal("工具表缺少 events")
	}
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("events schema: %v", err)
	}
	for _, key := range []string{"after", "kinds", "timeout_ms"} {
		if _, ok := schema.Properties[key]; !ok {
			t.Fatalf("events schema 缺少 %s", key)
		}
	}
	if len(schema.Required) != 0 {
		t.Fatalf("events 不应有必填参数，得到 %v", schema.Required)
	}
}

// TestEventsToolCall 钉 events 的分发与空结果形状：超时返回空数组和 cursor，
// 不是错误。
func TestEventsToolCall(t *testing.T) {
	s := &Server{mgr: &browser.Manager{}}
	out, err := s.execute(context.Background(), "test", "events",
		json.RawMessage(`{"after":0,"timeout_ms":1,"kinds":["tab.created"]}`))
	if err != nil {
		t.Fatalf("events: %v", err)
	}
	if out == nil {
		t.Fatal("events returned nil outcome")
	}
	data, ok := out.Data.(map[string]any)
	if !ok {
		t.Fatalf("events data = %#v", out.Data)
	}
	events, ok := data["events"].([]browser.Event)
	if !ok || len(events) != 0 {
		t.Fatalf("events = %#v", data["events"])
	}
	if data["cursor"] != uint64(0) {
		t.Fatalf("cursor = %#v", data["cursor"])
	}
}

// TestConsoleToolSpec 钉 console 工具的形状：四个动作、无必填参数、过滤器齐全。
func TestConsoleToolSpec(t *testing.T) {
	var spec *ToolSpec
	for i := range Tools {
		if Tools[i].Name == "console" {
			spec = &Tools[i]
			break
		}
	}
	if spec == nil {
		t.Fatal("工具表缺少 console")
	}
	var schema struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(spec.Schema, &schema); err != nil {
		t.Fatalf("console schema: %v", err)
	}
	want := []string{"list", "get", "clear", "wait"}
	got := schema.Properties["action"].Enum
	if len(got) != len(want) {
		t.Fatalf("console action enum = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("console action enum = %v，期望 %v", got, want)
		}
	}
	for _, key := range []string{"level", "text_contains", "source", "since", "limit", "id", "timeout_ms", "tab"} {
		if _, ok := schema.Properties[key]; !ok {
			t.Fatalf("console schema 缺少 %s", key)
		}
	}
	if len(schema.Required) != 0 {
		t.Fatalf("console 不应有必填参数，得到 %v", schema.Required)
	}
}
