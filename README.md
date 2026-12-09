# mcp_projects — 独立 MCP 侧程序

本目录下的模块都是**自包含 Go module**（各自有 `go.mod`，不参与根模块），
由 ada-go 以独立进程方式启动。构建统一走仓库根目录的脚本：

> 四个 MCP 服务（`adago_design` / `browser_use` / `computer_use` / `mem_go`）统一使用
> `github.com/mark3labs/mcp-go`，并遵循同一套 `internal/mcp` 目录约定：
> `NewServer` 装配、`toolset.go` 里的 `Tool` / `ToolAnnotations` /
> `registerMCPTool` / `registerRawTool`、`textResult` / `imageResult` /
> `toolError` 结果 helper。
>
> `browser_use` 与 `computer_use` 这两个手写 schema 的模块共用同一条注册路径与同一套
> 传输形状：`Tool.Annotations` 下发 MCP 风险标注、`NewHTTPHandler(*server.MCPServer)`
> 提供无状态 Streamable HTTP + `/healthz`、失败统一成 `isError` 的
> `code: message` + `hint:` 信封、JSON 结果同时给 `structuredContent`。
>
> 四个服务还各带 2 个 MCP 提示词（`prompts/list` / `prompts/get`）：模板只描述
> "按什么顺序用哪些工具"，渲染成纯文本、不执行动作也不依赖业务进程，因此在没有
> App 运行时也能列出与取回；客户端不支持 prompts 时按普通工具调用即可。

```powershell
# 只构建两个二进制
.\scripts\build-mcp.cmd

# 构建并把 computer-use 注册进当前工作区 .adago/mcp.json
.\scripts\build-mcp.cmd -Register

# 注册到用户级 ~/.adago/mcp.json（所有工作区可用）
.\scripts\build-mcp.cmd -Register -Scope global

# 额外把 browser-use 也注册成 MCP server（默认不注册：
# 官方 browser-use 插件会自动发现并启动它，工具更全）
.\scripts\build-mcp.cmd -Register -IncludeBrowserUseMcp
```

PowerShell 等价写法：

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build-mcp.ps1 [-Register] [-Scope global] [-IncludeBrowserUseMcp]
```

脚本会以 `GOWORK=off` / `CGO_ENABLED=0` 构建，并保证产物落在 ada-go 直接查找的位置。

## 产物与 ada-go 的消费方式

| 模块 | 产物 | ada-go 怎么用 |
|---|---|---|
| `browser_use` | `mcp_projects/browser_use/bin/browser-use.exe` | 官方插件 `browser-use` 自动按这个路径查找可执行文件；也可用 `BROWSER_USE_EXE` 覆盖。无需 MCP 配置 |
| `computer_use` | `mcp_projects/computer_use/bin/computer-use.exe` | 走 `mcp-client` 插件：`computer-use mcp --spawn`（stdio），或 `computer-use mcp --http --port 8767`（Streamable HTTP）。`-Register` 会写入 `.adago/mcp.json` 或 `~/.adago/mcp.json` |
| `cron` | `mcp_projects/cron/bin/cron.exe` | 网关按「可执行文件同目录」启动；桌面构建由 `desktop/main.cjs` 自动编译，单独构建用 `make cron` |
| `adago_design` | `mcp_projects/adago_design/bin/adago-design.exe` | 设计体系 MCP（多体系 Token/组件 + 无限画布 + 画稿矩阵排版 + 截图回传 + 体系管理 + SVG 图标管理与图标设计器 + 品牌 Logo 工作台）。缺省 `adago-design.exe serve` 打开 **mygo 原生窗口**（内嵌 WebView 画布页，状态条/托盘/单实例），同端口暴露 HTTP MCP；`serve -browser` 回退系统浏览器，`mcp` 为 stdio 无窗口（`-window` 可同时开窗）。`-Register -IncludeAdagoDesignMcp` 会写入 mcp.json；详见 `adago_design/README.md` |

`computer_use` 的 `.adago/mcp.json` 条目：

```json
{
  "id": "computer_use",
  "transport": "stdio",
  "command": "E:\\codes\\go_projects\\ada_go\\mcp_projects\\computer_use\\bin\\computer-use.exe",
  "args": ["mcp", "--spawn"],
  "enabled": true
}
```

写入后重载插件（插件页「重载」或重启 ada-go），
`/ext/mcp-client/servers` 会出现这个 server，工具进入工具目录。

## 前置条件

- Go **1.27.3+**（两个模块的 `go.mod` 要求；脚本会触发工具链下载）。
- Windows：`browser-use`、`adago-design` 用 `-H windowsgui` 链接（无控制台；adago-design 日志写 `<data>\adago-design.log`，exe 图标由 `assets/icon.ico` + `rsrc_windows_amd64.syso` 提供）；`computer-use` 依赖 Win32，仅 Windows 可运行。
- `computer_use` 依赖 `github.com/egoist/mygo v0.7.4`（已写入其 `go.mod` / `go.sum`）。

单独的模块构建（调试用）：

```powershell
cd mcp_projects/browser_use
GOWORK=off go build -o bin/browser-use.exe .
cd ../computer_use
GOWORK=off go build -o bin/computer-use.exe .
```

## Skill 说明

每个 MCP 服务都在模块内提供一份 Agent Skill（`SKILL.md`，YAML frontmatter +
操作规范、工具速查与安全约束）：

| 服务 | Skill |
|---|---|
| `adago_design` | [adago-design/SKILL.md](adago_design/.agents/skills/adago-design/SKILL.md) |
| `browser_use` | [browser-use/SKILL.md](browser_use/.agents/skills/browser-use/SKILL.md) |
| `computer_use` | [computer-use/SKILL.md](computer_use/.agents/skills/computer-use/SKILL.md) |
| `mem_go` | [mem-go-memory/SKILL.md](mem_go/.agents/skills/mem-go-memory/SKILL.md) |


