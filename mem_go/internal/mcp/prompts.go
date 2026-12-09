package mcp

// 本文件是 MCP 提示词模板（prompts/list / prompts/get）：把"先召回再回答"与
// "从对话里提炼记忆"两个常见流程写成可参数化的开局。模板只讲用哪些工具、
// 按什么顺序，不读写记忆库。

import (
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerPrompts 注册本服务的提示词模板。数量与 README 里的表一致，
// prompts_test.go 会校验。
func registerPrompts(srv *server.MCPServer) {
	registerPrompt(srv, mcpgo.NewPrompt("memory_recall",
		mcpgo.WithPromptDescription("回答前先召回相关长期记忆：多角度检索、只引用真正相关的条目、标明来源。"),
		mcpgo.WithArgument("question", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription("要回答的问题或任务。")),
		mcpgo.WithArgument("scope",
			mcpgo.ArgumentDescription("记忆命名空间；缺省用 default。")),
	), memoryRecallPrompt)

	registerPrompt(srv, mcpgo.NewPrompt("memory_capture",
		mcpgo.WithPromptDescription("从当前对话里提炼值得长期记住的事实与偏好，用 memory_store 写入（先去重）。"),
		mcpgo.WithArgument("topic", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription("要提炼的主题，例如「用户的构建习惯」。")),
		mcpgo.WithArgument("scope",
			mcpgo.ArgumentDescription("写入的命名空间；缺省用 default。")),
	), memoryCapturePrompt)
}

// memoryRecallPrompt 渲染"先召回再回答"的提示词；question 必填。
func memoryRecallPrompt(args map[string]string) string {
	question := strings.TrimSpace(args["question"])
	if question == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("先召回相关记忆，再回答这个问题：")
	b.WriteString(question)
	b.WriteString("\n")
	if scope := strings.TrimSpace(args["scope"]); scope != "" {
		b.WriteString("范围：scope = ")
		b.WriteString(scope)
		b.WriteString("\n")
	}
	b.WriteString(`
1. 用 memory_search 召回：把问题拆成关键实体与同义词，各搜一次，而不是只搜整句。
2. 只保留真正相关的条目；不相关的不要引用，也不要拿来凑数。
3. 需要完整内容时用 memory_get 取单条，不要凭搜索摘要编造细节。
4. 回答里标明用到了哪些记忆（ID 或原文片段）；记忆之间冲突时如实列出两种说法。
5. 记忆里没有就说没有，再按常识回答，并说明这部分不是来自记忆。

不要在这条流程里写库：除非用户明确要求记住，否则只用只读工具。`)
	return b.String()
}

// memoryCapturePrompt 渲染"提炼并写入记忆"的提示词；topic 必填。
func memoryCapturePrompt(args map[string]string) string {
	topic := strings.TrimSpace(args["topic"])
	if topic == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("从当前对话里提炼与「")
	b.WriteString(topic)
	b.WriteString("」有关的长期记忆：\n")
	if scope := strings.TrimSpace(args["scope"]); scope != "" {
		b.WriteString("写入范围：scope = ")
		b.WriteString(scope)
		b.WriteString("\n")
	}
	b.WriteString(`
1. 先 memory_search 查一遍，避免写入与现有记忆语义重复的条目。
2. 只提炼稳定、可复用的事实与偏好；一次性的任务细节、临时的数字不要写。
3. 每条记忆写成一句自足的话（不依赖上下文），并给出合适的类型与重要度。
4. 用 memory_store 写入；与已有记忆冲突时，先用 memory_get 看清原文，再决定更新哪一条。
5. 最后列出写入/更新的条目 ID，以及哪些候选被你判定为"不值得记"及原因。

用户明确说"不要记"的内容一律不写。`)
	return b.String()
}
