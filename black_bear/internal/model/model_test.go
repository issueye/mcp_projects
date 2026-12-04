package model

import (
	"encoding/json"
	"testing"
)

// TestValidTransport 覆盖 transport 白名单:只认 SPEC 允许的四种取值。
func TestValidTransport(t *testing.T) {
	valid := []string{TransportStdio, TransportHTTP, TransportSSE, TransportStream}
	for _, v := range valid {
		if !ValidTransport(v) {
			t.Fatalf("%q 应当合法", v)
		}
	}

	invalid := []string{"websocket", "", "STDIO", "streamable_http", "tcp"}
	for _, v := range invalid {
		if ValidTransport(v) {
			t.Fatalf("%q 不该被认作合法 transport", v)
		}
	}
}

// TestIsErrorLevel 覆盖 issue 级别判断:只有 error 级才算"有问题"。
func TestIsErrorLevel(t *testing.T) {
	if IsErrorLevel(nil) {
		t.Fatal("空 issue 列表不该被认为是 error")
	}
	if IsErrorLevel([]Issue{{Level: LevelWarn}, {Level: LevelInfo}}) {
		t.Fatal("只有 warn/info 时不该返回 true")
	}
	if !IsErrorLevel([]Issue{{Level: LevelWarn}, {Level: LevelError}}) {
		t.Fatal("含一条 error 时应返回 true")
	}
}

// TestMCPServerRuntimeFieldsNotSerialized 覆盖 SPEC 第 4 节的关键约束:
// SourceFile / SourceKind 带 json:"-",绝不能进 library.json 或导出的 mcp.json。
func TestMCPServerRuntimeFieldsNotSerialized(t *testing.T) {
	srv := MCPServer{
		ID:         "mem-go",
		Transport:  TransportStdio,
		Command:    "memmcp",
		SourceFile: `C:\secret\path\mcp.json`,
		SourceKind: SourceKindFile,
	}

	raw, err := json.Marshal(srv)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}

	for _, banned := range []string{"SourceFile", "SourceKind", "secret"} {
		if containsStr(string(raw), banned) {
			t.Fatalf("运行时字段 %q 不该被序列化,实际: %s", banned, raw)
		}
	}

	// 反向:反序列化时也不该从 JSON 里读回这两个字段。
	var back MCPServer
	if err := json.Unmarshal([]byte(`{"id":"x","transport":"stdio","SourceFile":"evil"}`), &back); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if back.SourceFile != "" {
		t.Fatalf("SourceFile 不该从 JSON 读入,实际 %q", back.SourceFile)
	}
}

// TestSkillBodyNotSerialized 覆盖 Skill.Body 带 json:"-":列表接口不返回正文。
func TestSkillBodyNotSerialized(t *testing.T) {
	sk := Skill{
		ID:          "pdf-tools",
		Name:        "pdf-tools",
		Description: "处理 PDF",
		Path:        `C:\skills\pdf-tools\SKILL.md`,
		Body:        "这里是很长的正文内容,列表接口不该把它吐出去",
	}

	raw, err := json.Marshal(sk)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if containsStr(string(raw), "很长的正文内容") {
		t.Fatalf("Body 不该被序列化,实际: %s", raw)
	}

	// 对照:前 7 个对外字段必须都在。
	for _, want := range []string{`"id"`, `"name"`, `"description"`, `"path"`, `"root"`, `"size"`, `"modifiedUnix"`} {
		if !containsStr(string(raw), want) {
			t.Fatalf("对外字段 %s 应当被序列化,实际: %s", want, raw)
		}
	}
}

// TestMCPServerEnabledPointer 覆盖 *bool 语义:必须能区分"未写"与"写了 false"。
func TestMCPServerEnabledPointer(t *testing.T) {
	yes, no := true, false

	withTrue, err := json.Marshal(MCPServer{ID: "a", Transport: TransportStdio, Enabled: &yes})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if !containsStr(string(withTrue), `"enabled":true`) {
		t.Fatalf("enabled=true 应被写出,实际: %s", withTrue)
	}

	withFalse, err := json.Marshal(MCPServer{ID: "b", Transport: TransportStdio, Enabled: &no})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if !containsStr(string(withFalse), `"enabled":false`) {
		t.Fatalf("enabled=false 是显式值,必须写出(不能被 omitempty 吞掉),实际: %s", withFalse)
	}

	unset, err := json.Marshal(MCPServer{ID: "c", Transport: TransportStdio})
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	if containsStr(string(unset), "enabled") {
		t.Fatalf("未设置 enabled 时应当省略,实际: %s", unset)
	}
}

func containsStr(haystack, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
