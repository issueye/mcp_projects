---
name: black-bear
description: 管理本机 MCP server 配置与 Agent SKILL。需要浏览/校验/搜索 mcp.json 与 SKILL、把配置导入自建库、或连接某个 MCP 列出工具并试跑一次工具时使用。
---

# black_bear

black_bear 同时是**桌面管理台**和**stdio MCP server**。作为 agent，你用它的 11 个
`bb_*` 工具完成：发现配置 → 校验 → 查库 → 真连真调 → 导入导出。

## 起手式（不要跳步）

1. `bb_status`：确认数据目录、扫描到的 mcp 文件（含"未找到"）、库统计。先知道自己在管哪份数据。
2. `bb_mcp_list` / `bb_skill_list`：看有什么。都支持 `idPrefix` 前缀过滤。
3. `bb_scan`：扫描一个尚未纳入配置的 `mcp.json` 或 skill 目录，只看发现项，**不写库**。
4. `bb_mcp_probe`：连接某个 MCP 并列出它的真实工具；
5. `bb_mcp_call`：调用其中某个工具。**必须传 `confirm:true`**，否则返回 `confirm_required`。

写库/写盘同样需要确认：`bb_import`、`bb_export` 都要 `confirm:true`，且都会先备份旧文件为
`*.bak-<时间戳>`。

## 工具速查

| 工具 | 什么时候用 | 关键参数 |
|---|---|---|
| `bb_status` | 起手、排障 | 无 |
| `bb_scan` | 看一个新文件/目录里有什么 | `path`（绝对路径）、`kind`（auto/mcp/skill） |
| `bb_mcp_list` | 找 MCP 的 id | `idPrefix` |
| `bb_mcp_probe` | 验证配置能不能连、有哪些工具 | `id`、`timeoutSec` |
| `bb_mcp_call` | 真跑一次工具看结果 | `id`、`tool`、`args`、`confirm:true` |
| `bb_skill_list` | 找 SKILL 的 id、看 issue 数 | `idPrefix` |
| `bb_skill_search` | 按关键词找 skill | `query`、`limit` |
| `bb_skill_read` | 读正文，大文件分段 | `id`、`offset`、`limit` |
| `bb_validate` | 校验单个/全部 SKILL | `id`（留空=全部） |
| `bb_import` | 收进自建库 | `path`、`kind`、`confirm:true` |
| `bb_export` | 把库写成 mcp.json / skill 目录 | `kind`(mcp/skill)、`id`、`dest`、`confirm:true` |

## 操作规范

- **先探测再调用**：`bb_mcp_call` 需要准确的工具名与参数；先 `bb_mcp_probe` 拿
  `inputSchema`，再按 schema 传 `args`。
- **一次只改一件事**：导入/导出是写操作，做完看返回的 `added` / `updated` / `issues`，
  再决定下一步。
- **issue 不是错误**：`bb_scan` / `bb_import` 返回的 issue 是"这条数据有问题但扫描继续"。
  按 `code` 与 `hint` 修配置或 SKILL，不要忽略 error 级 issue。
- **按 id 前缀找**：列表工具都支持 `idPrefix`；库与文件来源会合并去重（文件优先）。
- **大正文分段读**：`bb_skill_read` 用 `offset` / `limit` 按行取，不要一次拉全文。
- **失败按提示自纠**：错误是 `isError` 结果 + 稳定错误码（如 `not_found`、`probe.timeout`、
  `confirm_required`），不会中断会话。读 `提示:` 那一行改参数重试。

## 安全约束

- `bb_mcp_call` 会**真的执行**目标工具的副作用（写文件、发网络请求、操作浏览器）。
  只在你确实要试跑时调用，并且必须显式传 `confirm:true`；不要为了"看看会发生什么"而调用。
- `bb_mcp_probe` 的 stdio 传输会**启动子进程**，HTTP 传输会建立连接；它们不改配置，但属有
  副作用动作，别在循环里反复探测。
- 工具结果里的 `env` 只给**键名**（`envKeys`），值不会出现在结果里；不要试图通过导出或读文件
  绕过这一点去拿 token。
- `bb_import` / `bb_export` 会写库/写盘，虽然先备份也不能撤销外部副作用；`dest` 用绝对路径，
  别指向你不打算改的文件。
- 不要把 `~/.adago/black_bear` 之外的路径当作数据目录来写；`-data` 只是指定另一个工作目录。

## 常见错误码

| 码 | 含义 | 处理 |
|---|---|---|
| `confirm_required` | 没传 `confirm:true` | 看清楚操作影响后补上 |
| `not_found` | id 不存在 | 先 list/scan 拿到正确 id |
| `bad_request` | 参数缺失或取值非法 | 按提示修参数 |
| `scan_failed` | 路径读不到 / JSON 语法坏 | 确认路径与文件内容 |
| `library_unreadable` | library.json 坏 | 修文件或移走让它重建 |
| `probe.connect_failed` | 起不了子进程 / 连不上 URL | 查 command、PATH、端口 |
| `probe.timeout` | 超时（子进程已杀） | 调大 `timeoutSec` 或修配置 |
| `tool_returned_error` | 被调工具自己报错 | 读文本修参数 |

## 与管理台的分工

桌面管理台（`black-bear.exe` 默认子命令）提供同样的能力加上：可视化浏览、搜索、调用确认弹窗、
库页的导入/导出与备份清单（含「库内容」列表）、设置页编辑 `config.json`、**添加 MCP 表单**与
**配置组网关**，以及四个列表页的**右键菜单**：

- MCP 行：编辑信息（写回原 mcp.json 或库）、启用/停用、探测、调用、导入到库、复制、移除；
- SKILL 行：编辑 SKILL.md（保存前备份到 `<data>/trash`）、重新校验、导入到库、导出到目录、复制、移除；
- 库页备份行：复制路径、删除备份；页面空白处：导入 mcp.json / skill 目录、导出整库、刷新统计；
- 配置组行：编辑组、启停端点、复制端点 URL、导出 mcp.json、移除组。

移除遵循"先备份再动原文件"：MCP 文件条目写回源 mcp.json（写前 `*.bak-<时间戳>`）；
SKILL 文件条目与库内实体先复制到 `<data>/trash/<时间戳>-<随机>/` 再删除；库条目同时从配置组
成员里摘掉。所有移除都有二次确认。

数据目录与自建库是同一份，两边改动互相可见（管理台的"刷新"会重扫配置）。

## 配置组网关（`/mcp/{组名}`）

管理台运行时会在 `127.0.0.1:8790`（`config.json` 的 `gatewayPort`）暴露每个启用组：

- Streamable HTTP：`POST /mcp/{组名}`；SSE：`GET /mcp/{组名}` + `POST /mcp/{组名}/message`。
- 端点只暴露三个元工具：`mcp_tool_list`（列 `server/tool`）、`mcp_tool_info`（看 schema）、
  `mcp_tool_call`（按 `server`+`tool` 转发调用）；不要再去找 `<成员>__<工具>` 这种名字。
- 成员必须是自建库里的 id；成员连不上时端点仍服务其余成员，详情里能看到失败原因。
- 组端点随管理台进程存活，关掉窗口就消失；V1 只绑本机、无鉴权。

