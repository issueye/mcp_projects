# black_bear

本机 **MCP server 配置**与 **Agent SKILL** 的集中管理台。一个 Windows 原生窗口 + 一个
stdio MCP server，两处共用同一套数据目录、同一个自建库、同一批扫描逻辑。

- **管理台**：浏览、校验、搜索、导入/导出，并**真的连接** MCP server 列出工具、手动调用
  一次工具看结果；
- **MCP server**：让别的 agent 通过 11 个 `bb_*` 工具查询/校验/试跑同一批 MCP 与 SKILL。

规格与验收标准见 [SPEC.md](SPEC.md)。

## 快速开始

```powershell
# 构建（GOWORK=off + CGO_ENABLED=0 + -H windowsgui）→ bin\black-bear.exe
.\build.bat

# 打开管理台（默认子命令，也可显式写 gui）
.\bin\black-bear.exe

# 作为 stdio MCP server 运行（无窗口，stdout 是协议通道）
.\bin\black-bear.exe mcp

# 打印版本、数据目录、配置摘要与库统计
.\bin\black-bear.exe version

# 覆盖数据目录（也可用环境变量 BLACK_BEAR_DATA）
.\bin\black-bear.exe -data D:\bb-data
```

直接 `go build`/`go run` 也可以，但产物带控制台窗口；发布形态请用 `build.bat`。

## 数据目录

优先级：`-data <dir>` > 环境变量 `BLACK_BEAR_DATA` > `<UserHome>/.adago/black_bear`。

| 文件 | 作用 |
|---|---|
| `config.json` | 扫描配置（见下） |
| `library.json` | 自建库：MCP 条目 + SKILL 元信息 |
| `skills/<id>/SKILL.md` | 导入到库的 SKILL 全文 |
| `library.json.bak-<时间戳>`、`skills/<id>/SKILL.md.bak-<时间戳>` | 每次写库/导出前的备份 |

`config.json` 字段：

```json
{
  "mcpFiles": ["C:\\Users\\you\\.adago\\mcp.json"],
  "skillRoots": ["C:\\Users\\you\\.agents\\skills"],
  "searchRoots": ["D:\\projects"],
  "probeTimeoutSec": 20,
  "callTimeoutSec": 60,
  "maxScanDepth": 6
}
```

- `mcpFiles` 为空时用缺省候选：`<home>/.adago/mcp.json`、`<home>/.adago/.adago/mcp.json`，
  以及从当前工作目录向上最多 5 层找到的 `.adago/mcp.json`（不存在也会保留，标为"未找到"）。
- 读取容错：文件不存在 → 用缺省值；坏 JSON/无权限 → 报错并带上具体路径。
- 写入原子：临时文件 + rename。

## 文件格式

### mcp.json（三种形态都认）

```json
{"version": 1, "servers": [{"id": "mem-go", "transport": "stdio", "command": "memmcp", "args": ["-data", "D:\\mem"], "env": {"TOKEN": "..."}}]}
```

```json
[{"id": "a", "transport": "http", "url": "http://127.0.0.1:8788/mcp"}]
```

```json
{"servers": {"a": {"transport": "stdio", "command": "c"}}}
```

- `transport` 只认 `stdio` / `http` / `streamable-http` / `sse`；缺省时按有 `url` 判 http，否则 stdio。
- 单条缺 `id`、`transport` 非法、同文件 `id` 重复：记一条 error 级 issue 并跳过该条，
  不影响其他条目；文件读不到或 JSON 语法坏才是硬错误。

### SKILL.md

必须是 YAML frontmatter + 正文；本工具只解析平铺的 `key: value`：

```markdown
---
name: pdf-tools
description: 处理 PDF 的规范；当任务涉及 PDF 拆分/合并/提取时使用
---

## 步骤
1. ...
```

- 只认 `name` / `description`；支持 `"..."` / `'...'`、双引号里的 `\"`、行尾 `  #` 注释。
- 其余键、块标量（`|` / `>`）只记 info，不解析。
- 稳定错误码：`skill.name_missing`、`skill.description_missing`、`skill.description_long`、
  `skill.id_mismatch`、`skill.body_empty`、`skill.bom`。

### library.json

```json
{
  "version": 1,
  "mcpServers": [{"id": "mem-go", "transport": "stdio", "command": "memmcp"}],
  "skills": [{"id": "pdf-tools", "name": "pdf-tools", "description": "...", "relPath": "skills/pdf-tools/SKILL.md"}]
}
```

运行时字段（来源文件、来源类型、SKILL 正文）用 `json:"-"` 标注，不入库、不导出。

## 桌面管理台

窗口 1280×800，左侧导航四项，右侧详情可拖宽；每帧先 `theme.Apply(c)`，控件与颜色一律取自
Lobe 主题。

- **MCP 服务**：文件来源 + 库来源合并去重（文件优先）。详情显示 transport / command / args /
  URL / 来源 / 启用状态；`env` 只显示键名，值一律 `***`。
  - **连接并列出工具**：真连（stdio 起子进程、http 建连接），列出工具与 inputSchema
    （可展开），超时即杀子进程；
  - **调用工具**：Modal 选工具 + 填 JSON 参数 → **二次确认** → 结果展示在详情底部；
  - **导入到库**：把该条目的来源文件按 id 合并进库。
- **SKILL**：列表带 issue 计数；详情显示 name / description / 路径 / 大小 / 修改时间 /
  issue 列表，可**重新校验**、**导入到库**。
- **库**：库统计（MCP / SKILL / 备份数）、导入 mcp.json、导入 skill 目录、导出整库为
  mcp.json、导出单个 SKILL、备份清单（最新 12 条）。
- **设置**：`config.json` 的路径列表（可增删）、三个超时/深度数值、保存（写盘后立即重扫）。
- **状态条**：扫描到的 MCP/SKILL 数、库条目数、最近一次操作耗时、进行中的操作、最近错误。

交互约束：探测/调用/导入/导出期间按钮禁用；调用前必须二次确认；所有失败走 Toast
（同一错误只弹一次）；探测在 goroutine 里跑，结果回主循环，绝不让窗口卡死或崩溃。

## MCP 工具（11 个）

stdio：`black-bear mcp`。工具名是公开契约，不要改。

| 工具 | 作用 | 风险标注 |
|---|---|---|
| `bb_status` | 数据目录、配置摘要、库统计 | 只读 |
| `bb_scan` | 扫描指定 mcp.json / skill 目录（不写库） | 只读 |
| `bb_mcp_list` | 列 MCP（文件 + 库，id 前缀过滤） | 只读 |
| `bb_mcp_probe` | 连接并列出真实工具（起子进程/建连接） | 有副作用 |
| `bb_mcp_call` | 调用某 MCP 的某个工具，**必须 `confirm:true`** | destructive |
| `bb_skill_list` | 列 SKILL（目录 + 库） | 只读 |
| `bb_skill_search` | 搜 name / description / 正文 | 只读 |
| `bb_skill_read` | 读正文（offset/limit 行） | 只读 |
| `bb_validate` | 校验单个或全部 SKILL | 只读 |
| `bb_import` | 导入 mcp.json / skill 目录到库（**需 `confirm:true`**） | 写库 |
| `bb_export` | 导出整库 / 单个 SKILL（**需 `confirm:true`**） | 写盘 |

约定：

- 失败一律 `toolError`（`isError` 结果 + 稳定错误码 + 提示），**不**变成 JSON-RPC error；
- 常见错误码：`confirm_required`、`not_found`、`bad_request`、`scan_failed`、
  `import_failed`、`export_failed`、`no_store`、`library_unreadable`、`invalid_arguments`，
  以及 `probe.connect_failed` / `probe.initialize_failed` / `probe.list_tools_failed` /
  `probe.call_failed` / `probe.timeout`。
- **env 的安全边界**：工具结果只给 env 的**键名**（`envKeys`），值不会进
  `structuredContent`；导出到磁盘时才会写真实值（那是显式写盘动作）。UI 同样只显示键名。

## 开发

```powershell
$env:GOWORK='off'; $env:CGO_ENABLED='0'
go build ./...
go vet ./...
gofmt -l .
go test ./...              # 全量(含真实 stdio 端到端,会编译一次 exe,约 5s)
go test -short ./...       # 快速回归(跳过端到端)
```

测试覆盖：`config` / `skillmd` / `scan` / `store` / `probe` / `mcp` / `app` 七个包；
`app` 用 `ui.NewTester` 无窗口跑整窗视图（渲染、切页、env 打码、探测/调用结果）；
`mcp` 的 `TestStdioEndToEnd` 编译真实 exe 走一遍 stdio 握手。

## 已知限制

- HTTP 探测只接 URL，不带自定义 header / Bearer token；需要鉴权的 server（如
  `browser_use` 默认形态）目前探不通。
- MCP server 进程启动时扫一次配置，之后不自动重扫；新增的配置要重启，
  或先用 `bb_import` 进库。
- 同目录下多个 `*.skill.md` 共享父目录名作 id，会互相覆盖（一个目录放一个 skill）。
- 库文件并发写是 last-writer-wins（GUI 与 stdio server 同时写会丢更新）。
- 备份文件名精确到秒，同一秒内两次写会互相覆盖。

## 与 `mcp_projects` 其它模块的差异

- `internal/mcp/toolset.go` 在本模块多了一个可选字段 `Tool.Annotations`，用来显式覆盖
  mcp-go 默认的 `destructive=true` 标注。其它四个服务仍用旧版 `toolset.go`；若要按
  `mcp_projects/AGENTS.md` 铁律 2 统一，应把这套标注能力回灌到公共版本（需需求方确认，
  本次未改动其它模块）。
- 根 `AGENTS.md` / 根 `README.md` 的仓库地图还没有 black_bear；SPEC 8.5 要求先回报，
  所以本次没有改根文档。
- 依赖白名单只有三件（mygo / lobe-mygo / mcp-go）。schema 与调用结果用
  `layout.Block` + 等宽文本展示，没有用 lobe 的 `code` 包 —— 那个包会顺带拉入
  `rsc.io/qr`。

## 目录结构

```text
black_bear/
├── main.go                  # 子命令:mcp | version |(默认 GUI)
├── build.bat                # windowsgui 构建到 bin/
├── internal/
│   ├── model/               # 共享结构体(Issue / MCPServer / Skill)
│   ├── config/              # 数据目录解析 + config.json 原子读写
│   ├── skillmd/             # frontmatter 解析与校验
│   ├── scan/                # mcp.json 解析 + skill 目录递归
│   ├── store/               # library.json、导入导出、备份
│   ├── probe/               # MCP 连接探测与工具调用
│   ├── mcp/                 # 自身 MCP server(server.go / toolset.go / run.go)
│   └── app/                 # mygo + lobe-mygo 管理台
└── .agents/skills/black-bear/SKILL.md
```
