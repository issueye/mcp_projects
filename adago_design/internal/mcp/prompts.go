package mcp

// 本文件是 MCP 提示词模板（prompts/list / prompts/get）：把"按体系生成一页
// 界面"与"走查已有画布"两个常见流程写成可参数化的开局。模板只讲用哪些工具、
// 按什么顺序，不创建项目也不写画布。

import (
	"strings"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerPrompts 注册本服务的提示词模板。数量与 README 里的表一致，
// prompts_test.go 会校验。
func registerPrompts(srv *server.MCPServer) {
	registerPrompt(srv, mcpgo.NewPrompt("design_screen",
		mcpgo.WithPromptDescription("按指定设计体系生成一页界面：查 Token → 定画板 → 摆节点 → 走查。"),
		mcpgo.WithArgument("system", mcpgo.RequiredArgument(),
			mcpgo.ArgumentDescription("设计体系 id（apple / arco / douyin / miui / element-plus / antd / tdesign / material3）。")),
		mcpgo.WithArgument("kind",
			mcpgo.ArgumentDescription("页面类型：login / settings / feed / profile，或自定义描述。")),
		mcpgo.WithArgument("brief",
			mcpgo.ArgumentDescription("业务描述，例如「公司内部的工单系统登录页」。")),
	), designScreenPrompt)

	registerPrompt(srv, mcpgo.NewPrompt("design_review",
		mcpgo.WithPromptDescription("走查已有画布：体系一致性、字体授权、图标与尺寸契约，给出可执行的修正清单。"),
		mcpgo.WithArgument("project",
			mcpgo.ArgumentDescription("项目 ID；缺省用 project_list 里的第一个。")),
		mcpgo.WithArgument("focus",
			mcpgo.ArgumentDescription("只看某一类问题，例如「字体」「图标」「间距」。")),
	), designReviewPrompt)
}

// designScreenPrompt 渲染"生成一页界面"的提示词；system 必填。
func designScreenPrompt(args map[string]string) string {
	system := strings.TrimSpace(args["system"])
	if system == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("用设计体系「")
	b.WriteString(system)
	b.WriteString("」生成一页界面。\n")
	if kind := strings.TrimSpace(args["kind"]); kind != "" {
		b.WriteString("页面类型：")
		b.WriteString(kind)
		b.WriteString("\n")
	}
	if brief := strings.TrimSpace(args["brief"]); brief != "" {
		b.WriteString("业务描述：")
		b.WriteString(brief)
		b.WriteString("\n")
	}
	b.WriteString(`
1. design_systems 确认体系存在，再用 design_tokens 取颜色/字体/间距/圆角；不要凭记忆写十六进制色值。
2. project_create 建项目（已有就 project_list 查 ID），design_artboard 定画板尺寸（iPhone 393×852、Web 1440×900 等）。
3. design_preview 组合组件摆上画布；整页可直接用 design_screen（login/settings/feed/profile）。
4. 需要精确排版时用 canvas_layout 的二维矩阵编码，不要手算坐标。
5. 收尾用 design_audit 走查字体授权、图标一致性与尺寸契约，修完再报告。

只用该体系里真实存在的组件与 Token；体系里没有的组件要说明，而不是自己编一个名字。`)
	return b.String()
}

// designReviewPrompt 渲染"走查画布"的提示词；全部参数可选。
func designReviewPrompt(args map[string]string) string {
	var b strings.Builder
	b.WriteString("走查这个项目的画布，输出可直接执行的修正清单。\n")
	if project := strings.TrimSpace(args["project"]); project != "" {
		b.WriteString("项目：")
		b.WriteString(project)
		b.WriteString("\n")
	} else {
		b.WriteString("项目：先用 project_list 取第一个项目。\n")
	}
	if focus := strings.TrimSpace(args["focus"]); focus != "" {
		b.WriteString("只看这一类问题：")
		b.WriteString(focus)
		b.WriteString("\n")
	}
	b.WriteString(`
1. design_audit 跑体系级检查；需要逐个节点时传 node_id。
2. 对照 design_tokens 核对颜色/字体/间距是否来自 Token，而不是字面值。
3. 图标一致性：是否都来自该体系图标集，尺寸与描边是否统一。
4. 字体授权：商用字体是否在允许范围内。

每条问题写清：位置（节点 id / 画板）、违反的规则、建议的修法（用哪个组件或 Token）。没有问题就明确说"通过"，不要凑条目。`)
	return b.String()
}
