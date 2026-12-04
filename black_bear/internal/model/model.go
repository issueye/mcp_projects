// Package model 定义 black_bear 各层共享的数据结构。
//
// 这些结构是 config / scan / store / mcp / app 之间的唯一契约,改动会牵连全模块,
// 因此字段名与 json tag 以 SPEC.md 第 4 节为准,不要随手增删。
package model

// Issue 级常量:结构化问题的严重程度。
const (
	LevelError = "error"
	LevelWarn  = "warn"
	LevelInfo  = "info"
)

// Transport 取值:MCPServer.Transport 只允许这四种。
const (
	TransportStdio    = "stdio"
	TransportHTTP     = "http"
	TransportSSE      = "sse"
	TransportStream   = "streamable-http"
	SourceKindFile    = "file"
	SourceKindLibrary = "library"
)

// Issue 是一条面向人的结构化问题。Code 是稳定错误码(如 "skill.name_missing"),
// 模型与 UI 都靠它做分支,不要改已发布的码;Message 说明发生了什么,
// Hint 给出可自纠的下一步(可选)。
type Issue struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

// MCPServer 是一个 MCP server 配置项。前 7 个字段是对外契约(入库、导出、给 agent 看);
// SourceFile / SourceKind 是运行时字段,用 json:"-" 保证不写进 library.json 与导出的 mcp.json。
type MCPServer struct {
	ID        string            `json:"id"`
	Transport string            `json:"transport"`
	Command   string            `json:"command,omitempty"`
	Args      []string          `json:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"`
	URL       string            `json:"url,omitempty"`
	Enabled   *bool             `json:"enabled,omitempty"`

	// 运行时字段:来源文件绝对路径、来源类型("file" | "library")。
	SourceFile string `json:"-"`
	SourceKind string `json:"-"`
}

// Skill 是一个 Agent SKILL 条目。Body 是正文,列表接口不返回(用 json:"-"),
// 需要正文时走 bb_skill_read 或 store.GetSkill。
type Skill struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	Path         string  `json:"path"`
	Root         string  `json:"root"`
	Size         int64   `json:"size"`
	ModifiedUnix int64   `json:"modifiedUnix"`
	Body         string  `json:"-"`
	Issues       []Issue `json:"issues,omitempty"`
	// 运行时字段:来源类型("file" | "library")。库条目在详情里不能"再导入"。
	SourceKind string `json:"-"`
}

// Group 是一组具名的 MCP 集合：库里的引用键是成员 id，网关按 ID 暴露成 /mcp/{ID}。
// Members 的顺序即详情列表顺序，不做重排。
type Group struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"`
	Enabled bool     `json:"enabled,omitempty"`
	Note    string   `json:"note,omitempty"`
}

// ValidGroupID 报告 id 是否能直接作为 URL 路径段：1..32 个字符，
// 只用小写字母、数字、连字符与下划线。
func ValidGroupID(id string) bool {
	if id == "" || len(id) > 32 {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_':
		default:
			return false
		}
	}
	return true
}

// IsErrorLevel 判断一组 issue 里是否存在 error 级问题(列表排序/筛选用)。
func IsErrorLevel(issues []Issue) bool {
	for _, it := range issues {
		if it.Level == LevelError {
			return true
		}
	}
	return false
}

// ValidTransport 报告 transport 是否是 SPEC 允许的四种取值之一。
func ValidTransport(t string) bool {
	switch t {
	case TransportStdio, TransportHTTP, TransportSSE, TransportStream:
		return true
	}
	return false
}
