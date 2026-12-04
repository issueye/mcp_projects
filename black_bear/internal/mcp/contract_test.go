package mcp

import (
	"context"
	"encoding/json"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
)

// readOnlyTools 是 SPEC 5.6 表里标注"只读"的 7 个工具。
var readOnlyTools = []string{
	"bb_status",
	"bb_scan",
	"bb_mcp_list",
	"bb_skill_list",
	"bb_skill_search",
	"bb_skill_read",
	"bb_validate",
}

// listAllTools 拿一次 tools/list 的原始结果(走进程内客户端,与真实协议同路径)。
func listAllTools(t *testing.T) []mcpgo.Tool {
	t.Helper()
	sess := newTestSession(t, newTestDeps(t))
	res, err := sess.ListTools(context.Background(), mcpgo.ListToolsRequest{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	return res.Tools
}

// toolByName 在 tools/list 结果里按名字取工具。
func toolByName(tools []mcpgo.Tool, name string) (mcpgo.Tool, bool) {
	for _, tool := range tools {
		if tool.Name == name {
			return tool, true
		}
	}
	return mcpgo.Tool{}, false
}

// TestToolAnnotationsMatchSpec 验收②:11 个工具的 annotations 必须与 SPEC 5.6
// 的"风险标注"列逐条一致。
//
// 这条测试能抓住"mcp-go 默认把工具标成 destructive"的缺陷:
// NewTool 默认 ReadOnlyHint=false / DestructiveHint=true,若注册时不显式覆盖,
// 7 个只读工具会全部被判为破坏性,模型因此不敢调用。
func TestToolAnnotationsMatchSpec(t *testing.T) {
	tools := listAllTools(t)

	type want struct {
		readOnly    bool
		destructive bool
		idempotent  bool
		openWorld   bool
	}

	// 期望表:只读 7 个;probe 起进程但不改配置;call 真执行副作用;
	// import/export 写盘但先备份(不算破坏性)。
	wantMap := map[string]want{
		"bb_status":       {true, false, true, false},
		"bb_scan":         {true, false, true, false},
		"bb_mcp_list":     {true, false, true, false},
		"bb_skill_list":   {true, false, true, false},
		"bb_skill_search": {true, false, true, false},
		"bb_skill_read":   {true, false, true, false},
		"bb_validate":     {true, false, true, false},

		"bb_mcp_probe": {false, false, false, true},
		"bb_mcp_call":  {false, true, false, true},
		"bb_import":    {false, false, false, false},
		"bb_export":    {false, false, false, false},
	}

	if len(tools) != len(wantMap) {
		t.Fatalf("工具数 = %d, 期望 %d", len(tools), len(wantMap))
	}

	for _, tool := range tools {
		expect, ok := wantMap[tool.Name]
		if !ok {
			t.Fatalf("出现了 SPEC 之外的工具: %s", tool.Name)
		}

		a := tool.Annotations
		if a.ReadOnlyHint == nil {
			t.Errorf("%s: ReadOnlyHint 缺失", tool.Name)
			continue
		}
		if a.DestructiveHint == nil {
			t.Errorf("%s: DestructiveHint 缺失", tool.Name)
			continue
		}
		if a.IdempotentHint == nil {
			t.Errorf("%s: IdempotentHint 缺失", tool.Name)
			continue
		}
		if a.OpenWorldHint == nil {
			t.Errorf("%s: OpenWorldHint 缺失", tool.Name)
			continue
		}

		if *a.ReadOnlyHint != expect.readOnly {
			t.Errorf("%s: readOnlyHint = %v, 期望 %v", tool.Name, *a.ReadOnlyHint, expect.readOnly)
		}
		if *a.DestructiveHint != expect.destructive {
			t.Errorf("%s: destructiveHint = %v, 期望 %v", tool.Name, *a.DestructiveHint, expect.destructive)
		}
		if *a.IdempotentHint != expect.idempotent {
			t.Errorf("%s: idempotentHint = %v, 期望 %v", tool.Name, *a.IdempotentHint, expect.idempotent)
		}
		if *a.OpenWorldHint != expect.openWorld {
			t.Errorf("%s: openWorldHint = %v, 期望 %v", tool.Name, *a.OpenWorldHint, expect.openWorld)
		}
	}

	// 专门把 7 个只读工具钉一遍(这是缺陷 1 的核心症状)。
	for _, name := range readOnlyTools {
		tool, ok := toolByName(tools, name)
		if !ok {
			t.Fatalf("缺少只读工具 %s", name)
		}
		if tool.Annotations.ReadOnlyHint == nil || !*tool.Annotations.ReadOnlyHint {
			t.Errorf("%s 是只读工具,readOnlyHint 必须为 true", name)
		}
		if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Errorf("%s 是只读工具,destructiveHint 必须为 false", name)
		}
	}
}

// TestExportInputSchemaHasAllFields 验收②:bb_export 的 inputSchema 必须包含
// kind/id/dest/confirm 四个属性,且 required 只含 kind 与 dest。
//
// 这条测试能抓住缺陷 2:jsonschema tag 文本里出现 "WORD="(如 kind=skill)
// 会让 jsonschema.For 报 "tag must not begin with 'WORD='",WithInputSchema
// 静默 return,schema 退化成空对象。
func TestExportInputSchemaHasAllFields(t *testing.T) {
	tools := listAllTools(t)

	tool, ok := toolByName(tools, "bb_export")
	if !ok {
		t.Fatal("缺少 bb_export")
	}

	raw, err := json.Marshal(tool)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var doc struct {
		InputSchema struct {
			Type                 string                     `json:"type"`
			Properties           map[string]json.RawMessage `json:"properties"`
			Required             []string                   `json:"required"`
			AdditionalProperties *bool                      `json:"additionalProperties"`
		} `json:"inputSchema"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("解析 inputSchema 失败: %v (%s)", err, raw)
	}

	props := doc.InputSchema.Properties
	if len(props) != 4 {
		t.Fatalf("bb_export 的 inputSchema 应有 4 个属性,实际 %d 个: %v", len(props), keysOf(props))
	}
	for _, name := range []string{"kind", "id", "dest", "confirm"} {
		if _, ok := props[name]; !ok {
			t.Errorf("bb_export 的 inputSchema 缺少属性 %q,实际: %v", name, keysOf(props))
		}
	}

	req := doc.InputSchema.Required
	if len(req) != 2 {
		t.Fatalf("required 应恰好 2 项(kind/dest),实际 %d 项: %v", len(req), req)
	}
	hasKind, hasDest := false, false
	for _, r := range req {
		switch r {
		case "kind":
			hasKind = true
		case "dest":
			hasDest = true
		}
	}
	if !hasKind || !hasDest {
		t.Fatalf("required 必须恰好含 kind 与 dest,实际: %v", req)
	}

	if doc.InputSchema.AdditionalProperties == nil || *doc.InputSchema.AdditionalProperties {
		t.Fatalf("bb_export 的 additionalProperties 应为 false")
	}
}

// TestInputSchemaNotSilentlyEmpty 是缺陷 2 的系统性护栏:
// 除无参工具外,任何工具的 inputSchema.properties 都不该为空。
// jsonschema tag 写坏时 WithInputSchema 会静默失败,只有这种断言能发现。
func TestInputSchemaNotSilentlyEmpty(t *testing.T) {
	// bb_status 是唯一的无参工具(struct{}),允许空 properties。
	noArgs := map[string]bool{"bb_status": true}

	tools := listAllTools(t)
	for _, tool := range tools {
		if noArgs[tool.Name] {
			if len(tool.InputSchema.Properties) != 0 {
				t.Errorf("%s 是无参工具,不该有 properties: %v", tool.Name, keysOfAny(tool.InputSchema.Properties))
			}
			continue
		}
		if len(tool.InputSchema.Properties) == 0 {
			t.Errorf("%s 的 inputSchema.properties 为空 —— jsonschema tag 很可能写坏了(如含 WORD=)", tool.Name)
		}
	}

	// 几个关键工具逐个点名,确保模型知道该传什么。
	for name, minProps := range map[string]int{
		"bb_export":     4,
		"bb_import":     3,
		"bb_mcp_call":   5,
		"bb_scan":       2,
		"bb_skill_read": 3,
	} {
		tool, ok := toolByName(tools, name)
		if !ok {
			t.Fatalf("缺少工具 %s", name)
		}
		if len(tool.InputSchema.Properties) < minProps {
			t.Errorf("%s 的 properties 只有 %d 个,期望至少 %d 个: %v",
				name, len(tool.InputSchema.Properties), minProps, keysOfAny(tool.InputSchema.Properties))
		}
	}
}

// TestProbeOutputSchemaToolInputIsObject 验收②:bb_mcp_probe 的 outputSchema 里
// tools.items.properties.inputSchema 必须是 object 类型,不能是 array。
//
// 这条测试能抓住缺陷 3:probe.ToolInfo.InputSchema 曾是 json.RawMessage(底层
// []byte),被 jsonschema 推导成 {type:[null,array], items:{type:integer}}
// (即"整数数组"),客户端按 schema 校验真实对象 schema 时会判为不合规。
func TestProbeOutputSchemaToolInputIsObject(t *testing.T) {
	tools := listAllTools(t)

	tool, ok := toolByName(tools, "bb_mcp_probe")
	if !ok {
		t.Fatal("缺少 bb_mcp_probe")
	}

	// 直接从 OutputSchema 结构里取,避免依赖 JSON 序列化的细节。
	out := tool.OutputSchema
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("marshal outputSchema: %v", err)
	}

	var doc struct {
		Properties map[string]struct {
			Items struct {
				Properties map[string]struct {
					Type any `json:"type"`
				} `json:"properties"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("解析 outputSchema 失败: %v (%s)", err, raw)
	}

	toolsProp, ok := doc.Properties["tools"]
	if !ok {
		t.Fatalf("outputSchema 缺少 tools 属性: %s", raw)
	}
	inputSchemaProp, ok := toolsProp.Items.Properties["inputSchema"]
	if !ok {
		t.Fatalf("tools.items.properties 缺少 inputSchema: %s", raw)
	}

	// type 可能是 "object",也可能是 ["null","object"] 这种 nullable 形式。
	isObject := false
	switch v := inputSchemaProp.Type.(type) {
	case string:
		isObject = v == "object"
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == "object" {
				isObject = true
			}
			if s, ok := item.(string); ok && s == "array" {
				t.Fatalf("inputSchema.type 含 array —— RawMessage 被当成了字节数组: %v", v)
			}
		}
	}
	if !isObject {
		t.Fatalf("tools.items.properties.inputSchema.type 应为 object,实际 %v (原始: %s)", inputSchemaProp.Type, raw)
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// keysOfAny 是 map[string]any 版本的 keysOf(给 mcp-go 的 ToolArgumentsSchema 用)。
func keysOfAny(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
