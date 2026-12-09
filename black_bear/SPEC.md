# black_bear — MCP 与 SKILL 集中管理工具 · V1 规格

> 本文件是**需求方(项目经理助手)产出的落地契约**,编码侧按本文件实现。
> 实现过程中的技术取舍由编码侧决定,但**验收标准和"不许做什么"不得擅自放宽**。
> 需求变更(加功能/改模型/换依赖)必须先回报,不许自行扩范围。

## 1. 目标与范围

一个 **Windows 原生桌面应用 + 一个 stdio MCP server**,用于在两处集中管理本机的
**MCP server 配置**与 **Agent SKILL**:

1. 桌面管理台:浏览、校验、搜索、导入/导出、**联调试跑**(真的启动 MCP server、
   列出它的工具、手动调用一次工具看结果);
2. 自身作为 stdio MCP server,让别的 agent 能查询/校验/试跑同一批 MCP 与 SKILL。

**V1 明确不做**:远端仓库检索与联网安装、进程常驻守护、自动改写别人的运行中配置、
SKILL 编辑器、多用户/权限体系、Linux/macOS 打包。

## 2. 技术基线(硬约束)

| 项 | 取值 |
|---|---|
| module | `blackbear`(目录 `E:\codes\go_projects\mcp_projects\black_bear`) |
| go 指令 | `go 1.27.3`(与 adago_design / browser_use 一致) |
| 构建 | `GOWORK=off`、`CGO_ENABLED=0`(GUI 链接用 `-H windowsgui` 由 build.bat 提供) |
| UI | `github.com/egoist/mygo` + `github.com/lobehub/lobe-mygo`,**版本直接沿用** `E:\codes\go_projects\mcp_projects\browser_use\go.mod` 里 require 的版本,不要升级 |
| MCP | `github.com/mark3labs/mcp-go v0.52.0`(客户端 + 服务端都从这里来) |
| 目录约定 | 照 `E:\codes\go_projects\mcp_projects\AGENTS.md` 第 3 节:`internal/mcp/server.go`(NewServer)+ `toolset.go`(Tool/registerMCPTool/textResult/toolError) |

禁止引入其他第三方依赖(尤其 YAML 库、ORM、WebView 库)。gofmt 必须干净。

## 3. 目录结构(目标形态)

```text
black_bear/
├── go.mod / go.sum
├── main.go                 # 子命令分发:mcp | gui(默认) | version
├── build.bat               # GOWORK=off CGO_ENABLED=0 -H windowsgui 构建到 bin/black-bear.exe
├── README.md               # 用法、子命令、数据目录、端口/传输
├── SPEC.md                 # 本文件
├── assets/icon.ico         # 可后补;没有则不要引用
├── .agents/skills/black-bear/SKILL.md   # 给使用者的 agent 技能
└── internal/
    ├── model/              # 共享结构体(MCPServer / Skill / Issue / SourceFile)
    ├── config/             # config.json 读写 + 默认值 + 数据目录解析
    ├── skillmd/            # SKILL.md frontmatter 解析 + 校验
    ├── scan/               # mcp.json 扫描、skill 目录递归扫描
    ├── store/              # 自建库 library.json 读写 + 导入/导出(round-trip)
    ├── probe/              # MCP 连接探测与工具调用(stdio / streamable-http)
    ├── mcp/                # black_bear 自身 MCP server:server.go / toolset.go / run.go
    └── app/                # mygo + lobe-mygo 桌面 UI
```

## 4. 数据模型(`internal/model`)

```go
type Issue struct {
    Level   string `json:"level"`   // "error" | "warn" | "info"
    Code    string `json:"code"`    // 稳定错误码,如 "skill.name_missing"
    Message string `json:"message"` // 面向人,一句话
    Hint    string `json:"hint,omitempty"`
}

type MCPServer struct {
    ID        string            `json:"id"`
    Transport string            `json:"transport"`        // stdio | http | sse
    Command   string            `json:"command,omitempty"`
    Args      []string          `json:"args,omitempty"`
    Env       map[string]string `json:"env,omitempty"`
    URL       string            `json:"url,omitempty"`    // http/sse 用
    Enabled   *bool             `json:"enabled,omitempty"`
    // 运行时字段(不入库、不导出):来源文件绝对路径、来源类型
    SourceFile string `json:"-"`
    SourceKind string `json:"-"` // "file" | "library"
}

type Skill struct {
    ID          string    `json:"id"`     // 目录名(归一为小写 kebab)
    Name        string    `json:"name"`   // frontmatter name
    Description string    `json:"description"`
    Path        string    `json:"path"`   // SKILL.md 绝对路径
    Root        string    `json:"root"`   // 所在 skill 根目录
    Size        int64     `json:"size"`
    ModifiedUnix int64    `json:"modifiedUnix"`
    Body        string    `json:"-"`      // 正文,列表接口不返回
    Issues      []Issue   `json:"issues,omitempty"`
}
```

## 5. 各层行为规格

### 5.1 `internal/config`

- 数据目录:显式 `-data` > 环境变量 `BLACK_BEAR_DATA` > `<UserHome>/.adago/black_bear`。
- `config.json` 字段:`mcpFiles []string`(要扫描的 mcp.json 绝对路径)、`gatewayPort int`(配置组网关端口,缺省 8790)、
  `skillRoots []string`、`searchRoots []string`(按需递归找 SKILL.md 的目录)、
  `probeTimeoutSec int`(默认 20)、`callTimeoutSec int`(默认 60)、`maxScanDepth int`(默认 6)。
- 缺省值:`mcpFiles` = `<home>/.adago/mcp.json`、`<home>/.adago/.adago/mcp.json`(存在才算);
  另把"从当前工作目录向上最多 5 层找到的 `.adago/mcp.json`"也追加进来(不存在的路径忽略,但要在 UI 里显示为"未找到")。
- 读写必须**原子**(临时文件 + rename),并在无权限/坏 JSON 时返回可自纠的错误(带具体路径)。

### 5.2 `internal/skillmd`

- `ParseSkill(src []byte) (name, description string, body string, issues []Issue, err error)`:
  - 文件必须以 `---` 行开头;向下找闭合 `---`;中间逐行 `key: value`;
  - 支持 `"..."` / `'...'` 包裹(去引号、还原 `\"`),支持行尾 `  #` 注释;
  - 只认 `name`、`description`;其余键忽略但记一条 `info` issue;
  - 无 frontmatter → `error` 级 issue,不返回硬错误(便于列表继续跑)。
- `Validate(sk Skill) []Issue` 规则:
  - `skill.name_missing`(error):name 空;
  - `skill.description_missing`(error):description 空;
  - `skill.description_long`(warn):> 500 rune;
  - `skill.id_mismatch`(warn):目录名 ≠ 归一化 name;
  - `skill.body_empty`(warn):正文 < 20 字符;
  - `skill.bom`(warn):文件带 UTF-8 BOM。
- **不实现通用 YAML**(嵌套/多行块标量不做,遇到 `|`/`>` 记 `info` issue 即可)。

### 5.3 `internal/scan`

- `ParseMCPFile(path string) ([]model.MCPServer, []model.Issue, error)`:兼容
  `{"version":1,"servers":[{id,transport,command,args,env,url,enabled}]}`;
  也兼容"顶层直接是数组"和"servers 是 map<id,obj>"两种变体(各补 id)。缺 `id`、
  `transport` 非法(只认 stdio/http/streamable-http/sse)各记 error issue 并跳过该条,不影响其他条。
- `ScanSkillRoot(root string, maxDepth int) ([]model.Skill, error)`:递归找 `SKILL.md`
  与 `*.skill.md`,深度超限即停;跳过 `.git`、`node_modules`、`bin`;对每个文件调 skillmd 解析 + 校验。
- 路径一律**绝对化**并在返回前 `filepath.Clean`;符号链接不跟随(Windows 下忽略即可)。

### 5.4 `internal/store`(自建库)

- 库文件 `<data>/library.json`:`{"version":1,"mcpServers":[...],"skills":[{id,name,description,relPath}]}`。
- 技能文件实体:<data>/skills/<id>/SKILL.md(导入时复制全文,导出时复制回去)。
- 能力:
  - `ImportMCPServersFromFile(path)`、`ImportSkillsFromDir(dir)`(按 id 去重:已存在则更新 body 与 mtime,并返回 `updated:true`);
  - `ExportMCPFile(path)` → 生成 `{"version":1,"servers":[...]}`;
  - `ExportSkill(id, destRoot)` → 写到 `<destRoot>/<id>/SKILL.md`;
  - 所有写操作原子 + 先备份旧文件为 `*.bak-<timestamp>`(导入/导出都备份),失败可回退。
- 往返一致性:导入→导出→再导入,`mcpServers` 与 `skills` 的 id/name/description 集合必须相同(单测覆盖)。

### 5.5 `internal/probe`(联调)

- `Probe(ctx, srv model.MCPServer, timeout) (ProbeResult, error)`:
  - stdio:`client.NewStdioMCPClient(cmd, envSlice, args...)` → `Initialize` → `ListTools`;
  - http/sse:构造 Streamable HTTP 客户端(URL 缺省补 `/mcp`)→ `Start` → `Initialize` → `ListTools`;
  - 返回 `{ok, serverInfo, protocolVersion, tools:[{name,description,inputSchema?}], ms, errText}`;
  - **必须**:超时后用 `Close()` 杀子进程,不留孤儿进程;返回前关闭客户端。
- `Call(ctx, srv, tool string, args map[string]any, timeout)` → `{isError, text, structured, ms}`。
- 失败一律返回结构化结果 + 错误文本(不 panic、不泄漏环境变量里的 token 原文)。

### 5.6 `internal/mcp`(black_bear 自身 MCP server)

工具清单(**工具名固定,不许改名**;每个都有 object 输入 schema、output schema、非空 description):

| 工具 | 作用 | 风险标注 |
|---|---|---|
| `bb_status` | 数据目录、配置摘要、库统计 | 只读 |
| `bb_scan` | 扫描指定目录/mcp 文件,返回发现项(不写库) | 只读 |
| `bb_mcp_list` | 列 MCP(库/文件来源,支持 id 前缀过滤) | 只读 |
| `bb_mcp_probe` | 连接并列出真实工具(会启动子进程) | 有副作用(起进程) |
| `bb_mcp_call` | 调用某 MCP 的某个工具;**必须传 `confirm:true`** 才执行 | destructive |
| `bb_skill_list` | 列 SKILL(来源 root / 库) | 只读 |
| `bb_skill_search` | 关键词搜索 name/description/正文 | 只读 |
| `bb_skill_read` | 读 SKILL.md 正文(支持 offset/limit 行) | 只读 |
| `bb_validate` | 校验 SKILL(单个或全部),返回 issue 列表 | 只读 |
| `bb_import` | 把 mcp.json 或 skill 目录导入自建库 | 写库(需 `confirm:true`) |
| `bb_export` | 把库导出成 mcp.json / skill 目录 | 写盘(需 `confirm:true`) |

- 失败用 `toolError(code, msg, hint)`,**不要**把业务失败变成 JSON-RPC error。
- 入口:`black-bear mcp`(stdio),`NewServer(deps)` 供单测用 `client.NewInProcessClient` 打。

### 5.7 `internal/gateway`(配置组网关,`/mcp/{组名}`)

配置组是库里 MCP 的具名集合,存在 `library.json` 的 `groups` 字段(`id/name/members/enabled/note`);
网关随管理台进程启动,只绑 `127.0.0.1:{gatewayPort}`(缺省 8790)。每个启用中的组一个端点:

| 传输 | 请求 |
|---|---|
| Streamable HTTP | `POST /mcp/{组名}`;带 `Mcp-Session-Id` 的 `GET` 用于服务端通知 |
| SSE(legacy) | `GET /mcp/{组名}` 事件流;上行 `POST /mcp/{组名}/message` |
| SSE 兼容别名 | `GET /mcp/{组名}/sse` |

- 启动时逐个连接成员(stdio 起子进程、http 建连接),`Initialize` + `tools/list`,记住成员工具清单。
  端点**只注册三个元工具**,不把成员工具直接铺进 `tools/list`:
  - `mcp_tool_list`(`server?` / `query?`):返回 `{count,tools:[{server,tool,description}]}`;
  - `mcp_tool_info`(`server` / `tool`):返回该工具的说明与 `inputSchema`;
  - `mcp_tool_call`(`server` / `tool` / `arguments?`):转发到成员,返回成员原始结果。
- 成员失败不阻塞端点:三个元工具始终可用,继续服务其余成员;状态带 `running/degraded` 与每成员
  `connected/tools/err`。
- 未知 server / tool 返回 `isError` 文本 + 稳定码 `gateway.member_unreachable` / `gateway.call_failed`;
  组未运行返回 404 + `gateway.group_not_running`。
- 成员变化、启停、端口变更都会重建端点;旧 SSE 会话随之关闭。
- 成员必须是库里的 id;导出组走 `store.ExportGroupMCP`(只写组成员,写前备份)。

## 6. UI 规格(`internal/app`,mygo + lobe-mygo)

窗口 `1280x800`,标题 `black_bear · MCP & SKILL 管理台`;视觉为黑白「墨 · 纸」主题
(`internal/app/theme.go` 在 Lobe Token 上整体灰度化并覆盖墨/纸数值),每帧首行
`appTheme.Apply(c)`,颜色与控件一律走 `theme.TokensOf(c)` 与 `lobe-mygo` 组件,**不许自绘色板**。

布局(自上而下):

1. **标题栏**(`c.TitleBar()`,最小 44):「bb」字标(墨块 + 纸字) + 名称 + `Tag("本地 MCP · SKILL")` +
   `field.SearchBar`(快捷键 `mod+k`,按当前页的 name/description/command/url 过滤)+
   刷新 `ActionIcon`。
2. **主体**:左侧 `layout.DraggableSideNav`(280,可折叠为图标栏):`视图` 小标题 +
   导航五项(`MCP 服务` / `SKILL` / `库` / `配置组` / `设置`,行尾显示条目数)+ 底部"数据目录"
   两行路径与复制按钮。
3. **列表区**:`layout.ScrollArea`(Fade)+ `display.List`(Outlined、Compact)。页头是
   图标 + 标题 + 一句说明 + 右侧动作(MCP:数量标签;SKILL:数量标签 + 「全部 / 仅有 issue」
   `action.Segmented` 筛选)。空状态用 `display.Empty`,必须带下一步动作
   (`重新扫描` / `去设置页` / `去库页导入` / `清除筛选`),不许白屏。
4. **详情区**:右侧 `layout.DraggablePanel`(默认 420,可拖宽、可收起),**只在 MCP / SKILL / 配置组页出现**;库/设置页与没有选中项时不画,主区铺满。头部是图标 + 名称 + 标签 +
   复制 + 收起,字段值带复制按钮。
   - MCP:transport/启用标签、command/args/env 键名(值打码为 `***`)/url/来源文件;
     按钮 `连接并列出工具`(probe,运行中显示 `feedback.Spin`,结果按工具分块列出,可展开
     inputSchema)、`调用工具`(Modal:选工具 + 工具说明 + schema 折叠 + JSON 参数
     `field.TextArea` → 二次确认 → 结果显示在详情底部纯文本块)、`导入到库`。
   - SKILL:name/description/路径/大小/mtime/根目录/issue 列表(`feedback.Alert` 按 error/warn
     上色)、`导入到库`、`校验`。
5. **库页**:三块 `layout.Block` 统计卡(MCP / SKILL / 备份)+「库内容」卡片(列出
   `library.json` 里的 MCP 与 SKILL,点行跳到对应页面)+ 三张卡片(导入 / 导出 /
   备份);路径用 `field.Input` 手输绝对路径,写库/写盘前自动备份;页头有刷新。
6. **设置页**:`mcpFiles` / `skillRoots` / `searchRoots` / 「超时与深度」各一张卡片
   (路径列表可加/删,数值用 `field.InputNumber`,含 `gatewayPort`);`保存配置` / `放弃修改` 放在页头,
   草稿与生效配置不同时显示 `未保存` 标签,`放弃修改` 只在有改动时启用,
   保存(写 config 后 Toast 成功)后立即重扫;改端口会重建网关。
7. **配置组页**:列表(名称 / 成员数 / 工具数 / `/mcp/{id}` / 运行状态)+ 详情(端点 URL、SSE 与
   Streamable HTTP 标签、成员连接状态、`启动/停止端点`、导出 mcp.json);页头「新建组」弹层
   (组 id、名称、成员勾选),创建即启动。
8. **添加 MCP**:MCP 页头「添加 MCP」表单(id / 传输 / 命令 / 参数 / URL / env;env 值只写盘、
   列表与结果只显示键名),保存到自建库或 mcp.json(二次确认 + 写前备份),可选「保存后探测一次」。
9. **右键菜单**:MCP / SKILL / 库 / 配置组四个页面的列表行都带 `ContextMenu`;MCP 行可编辑信息
   (写回原来源)、启用/停用、探测、调用、导入到库、复制、移除;SKILL 行可编辑 `SKILL.md`
   (原文编辑,保存前备份到 `<data>/trash`)、重新校验、导入到库、导出到目录、复制、移除;
   配置组行可编辑组(id 只读)、启停端点、复制端点 URL、导出、移除;库页备份行可复制路径、
   删除备份。页面空白处右键给出该页的下一步(添加 / 重新扫描 / 导入 / 导出)。移除一律先
   二次确认:文件来源的 MCP 写回源 mcp.json(写前 `*.bak-<时间戳>`),SKILL 文件与库内实体
   先复制到 `<data>/trash` 再删,库条目同时从配置组成员里摘掉。
10. **状态条**:扫描到的 MCP/SKILL 数、库条目数、配置组数与运行端点数、最近一次操作耗时、
    进行中的操作、最近错误(红字截断)。
11. 所有失败走 `feedback.Toast`(同一错误只弹一次),不许静默失败。

**交互硬要求**:调用 MCP 工具前必须有确认弹窗(会有真实副作用);探测/调用期间
按钮进入禁用态;UI 不允许因 MCP 探测失败而崩溃(探测在 goroutine 里,结果回主循环)。

## 7. 命令行

```powershell
black-bear.exe                 # 打开管理台窗口
black-bear.exe mcp             # stdio MCP server(无窗口)
black-bear.exe version         # 打印版本 + 数据目录
black-bear.exe -data <dir> ... # 覆盖数据目录
```

## 8. 验收标准(编码侧必须自己逐条跑并打勾)

1. `GOWORK=off` + `CGO_ENABLED=0` 下 `go build ./...`、`go vet ./...`、`go test ./...` 全部退出码 0;
   `gofmt -l .` 对新增 `.go` 文件无输出。
2. 单测覆盖:frontmatter(正常/缺 name/带引号/带 BOM/无 frontmatter)、mcp.json(正常/坏 JSON/缺 id/非法 transport)、
   目录递归(嵌套/深度上限/跳过 .git)、store 往返一致、probe 用 in-process 假 MCP server 打通
   (Initialize+ListTools+CallTool 各一例)。
3. `bin\black-bear.exe mcp` 通过 mcp-go 客户端(或单测 `NewInProcessClient`)能 Initialize 并列出
   **11 个**工具,且每个工具都有非空 description 与 object 输入 schema。
4. UI 冒烟:双击启动不崩、五个页面可切换、无数据时显示 Empty、状态条有统计(截图或逐条自述)。
5. 配置组网关:两套传输都能握手(Streamable HTTP 与 SSE 各一例),工具名为 `<成员>__<工具>`,
   调用能转发到成员,成员缺失时端点仍运行且状态带失败原因。
6. 添加 MCP:表单校验(id/命令/URL)挡住非法输入;写 mcp.json 前二次确认且先备份;
   写库/写盘后刷新列表。
7. 负向标准:
   - 不在 `black_bear` 与 `<data>` 之外**隐式**写文件;只允许对用户显式指定的 mcp.json / 导出路径写入(写前备份),其余路径一概不碰;
   - 不修改 `adago_design` / `browser_use` / `computer_use` / `mem_go` / 根 `AGENTS.md` / 根 `README.md`
     (**如需在根 README 与 AGENTS 的仓库地图里加一行,先回报,由需求方决定**);
   - 不引入第 2 节之外的第三方依赖;
   - 不提交 `bin/`、`*.exe`、`*.db`、日志、`.bak-*`、临时文件。
8. 文档:模块 `README.md`(用法/子命令/数据目录/文件格式/工具表)、`.agents/skills/black-bear/SKILL.md`
   (YAML frontmatter + 操作规范 + 工具速查 + 安全约束),工具数变化时同步更新。



