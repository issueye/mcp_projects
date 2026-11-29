# adago_design — 设计体系 MCP 设计文档

一个「**设计体系 + 浏览器无限画布**」的 MCP 服务器：AI Agent 通过 MCP 工具读取
多套设计体系的 Design Token 与组件规范，把组件预览（真实 HTML/CSS 渲染）
以卡片形式摆放到浏览器里的**无限画布**上，做多体系并排对比、组合成页面、
并支持画布截图回传给 Agent。

- 模块位置：`mcp_projects/adago_design`（自包含 Go module，`GOWORK=off` 构建）
- 参考实现：`mcp_projects/browser_use`（单二进制多形态 + 回环 HTTP 控制面）、
  `mcp_projects/mem_go`（`mark3labs/mcp-go` 的工具注册模式）

## 1. 目标与非目标

### 目标

1. **多设计体系**：内置 Apple HIG（iOS）、火山引擎 Arco Design、抖音、
   小米 MIUI/HyperOS、Element Plus 五套体系的 Token 与组件数据，可扩展注册。
2. **真实渲染**：组件预览不是截图/图示，而是体系 Token 生成的真实 HTML+CSS，
   一份组件 HTML 结构 × 每体系一份皮肤 CSS，保证「同结构、异风格」可直接对比。
3. **无限画布**：浏览器打开 `http://127.0.0.1:<port>/`，画布支持平移/缩放/
   节点拖拽/框选/主题切换；节点是沙箱 iframe 渲染的预览卡片。
4. **MCP 工具**：Agent 通过 stdio MCP 读写画布、查询 Token、生成预览、截图回传。
5. **零外部依赖运行**：纯 Go 标准库 + mark3labs/mcp-go；不依赖 chromedp/CDP；
   截图由已打开的画布页面自己完成（`foreignObject` 序列化渲染）。

### 非目标（有意不做）

- 不做 Figma/Sketch 文件解析，不做矢量编辑器（画布只管「摆放与查看」）。
- 不做设计体系数据的在线抓取/同步（Token 内置于代码，标注为公开资料整理）。
- 不做多用户/鉴权体系：服务只绑 `127.0.0.1`，与 browser-use 同级信任。
- 不做 SVG 白板/画笔。

## 2. 总体架构

```
┌────────────┐  stdio (MCP)   ┌───────────────────────────────────────┐
│  AI Agent  │◄──────────────►│  adago-design.exe                     │
└────────────┘                │  ┌─────────┐  ┌─────────────────────┐ │
                              │  │mcp│  │ canvas HTTP (loopback)│ │
                              │  └────┬────┘  └─────────┬───────────┘ │
                              │       │   ┌─────────┐   │             │
                              │       └──►│ design  │◄──┘             │
                              │           │ (tokens │  REST + 截图任务 │
                              │           │+preview)│                 │
                              │           └─────────┘                 │
                              └───────────────────────────────────────┘
                                                ▲ HTTP
                                     ┌──────────┴──────────┐
                                     │ 浏览器：无限画布 UI   │
                                     │ (vanilla JS + iframe)│
                                     └─────────────────────┘
```

- **一个二进制，三种输入面**（同 browser-use）：
  - `adago-design.exe [serve]`：**原生窗口**（mygo + WebView2 内嵌画布页）+ HTTP MCP，
    人工与 Agent 共用一个进程（缺省形态）。
  - `adago-design.exe serve -browser`：旧形态，用系统默认浏览器打开画布（排障/回退）。
  - `adago-design.exe mcp`：stdio MCP + 无窗口画布服务（Agent 接入）；
    加 `-window`（或 `-open`）则同时创建原生窗口。
  - `serve -no-open` / `ADAGO_DESIGN_UI=none`：只跑服务，不打开任何界面。
- **HTTP MCP 端点（两种形态都有）**：画布服务的同一个监听端口上挂
  `POST /mcp`（Streamable HTTP，无状态：每请求一个临时会话，响应
  `application/json`，不用 SSE、不设 `Mcp-Session-Id`；`GET`/`DELETE` 回 405）。
  装配点写在 `app.Start(..., app.WithMCP(factory))`：`app` 不 import
  `mcp`（后者的测试引用 `app`，反向依赖会让测试包成环），所以由
  `main.go` 注入 `mcp.NewHTTPHandler(deps)`，再经 `canvas.Server.MCP`
  字段挂到 mux（按方法逐个注册，避免与 `GET /` 兜底路由冲突）。
  Agent 因此可以直接连 URL，不必 spawn 子进程，也不与已运行的画布服务抢
  「同数据目录唯一实例」。
- 端口：默认 `8788`，被占用则向上递增探测（最多 +20），实际地址通过
  `canvas_url` 工具与 `/api/health` 暴露。
- **单实例防护**：绑端口前先探测 `port..port+20` 是否已有**同数据目录**的实例
  （`/api/health` 回显 `server`/`data_dir`）。原生窗口模式在此之上还有一层
  mygo 单实例锁（锁名含数据目录哈希）：同目录第二次启动把命令行转交给已运行
  实例并唤起窗口；命中「无窗口实例」时，原生窗口进入故障卡（05/06 稿），
  不抢服务、不写数据；不同数据目录可共存。
- 数据目录：`%APPDATA%\adago-design\`（`--data`/`ADAGO_DESIGN_DATA` 覆盖），
  画布状态持久化为 `canvas.json`（原子写入 + `.bak`/`.bak2` 备份轮换，见 §4.1）；
  自定义体系在 `custom-systems/<id>.json`，体系停用/显示信息覆盖在
  `system-settings.json`（见 §3.5）。

## 3. 设计体系数据模型（internal/design）

```go
type System struct {
    ID, Name, Vendor, Description string   // id: "apple" | "volcano" | ...
    Family    string                       // "mobile" | "web" | "cross"
    Themes    []string                     // ["light","dark"]
    Style     StyleNotes                   // 风格要点（供 Agent 阅读的文字说明）
    Light     Tokens
    Dark      *Tokens
    Guideline []string                     // 使用守则（列表项）
}

type Tokens struct {
    Colors  map[string]Color        // 语义色 -> {value, usage}
    Type    TypeScale               // 字族 + 字号阶梯（size/weight/lineHeight）
    Spacing map[string]int          // 语义间距 -> px
    Radius  map[string]int          // 语义圆角 -> px
    Shadows map[string]string       // 语义阴影 -> CSS box-shadow
    Motion  map[string]string       // 语义动效 -> CSS（时长/缓动）
    Grid    int                     // 栅格基数（通常 4 或 8）
}
```

### 3.1 八套体系（公开资料整理，近似值）

| id | 名称 | 来源 | 主色 | 关键风格 |
|---|---|---|---|---|
| `apple` | Apple HIG (iOS) | Apple Human Interface Guidelines | systemBlue `#007AFF` | 8pt 栅格、连续圆角、SF Pro、毛玻璃层级 |
| `volcano` | 火山引擎 Arco Design | 字节跳动 Arco | arcoblue-6 `#165DFF` | 中性灰阶 text-1/2/3、轻描边、2/4/8 圆角阶梯 |
| `douyin` | 抖音设计体系 | 抖音公开视觉规范 | 抖音红 `#FE2C55` + 青 `#25F4EE` | 高饱和撞色、大圆角、沉浸式黑色 `#161823` |
| `xiaomi` | 小米 MIUI/HyperOS | 小米公开视觉规范 | 橙 `#FF6900` | MiSans、大圆角（16/24）、轻阴影、暖白 |
| `element` | Element Plus | Element Plus 主题变量 | primary `#409EFF` | 4px 圆角、清晰描边、`--el-*` 语义变量 |
| `ant` | Ant Design 5 | 蚂蚁 Ant Design 变量 | daybreak `#1677FF` | 6/8px 圆角、透明度文本四级、三段式阴影 |
| `tdesign` | 腾讯 TDesign | TDesign 变量 | brand `#0052D9` | 3/6/9 圆角阶梯、gray-1~4 分层、稳重描边 |
| `material` | Material Design 3 | Google Material You 基线 | `#6750A4` | 色对（on-color）、胶囊按钮、12-28 大圆角、surface 阶梯 |

每套体系含：`Colors`（语义色，light/dark 双主题，如可用）、`Type`
（字族+字号阶梯）、`Spacing`、`Radius`、`Shadows`、`Motion`、`Grid`，
外加 `Components` 组件清单（见 3.2）与 `Guideline` 使用守则。

**数据源（迭代 3-⑤）**：体系的单一真源是 `internal/design/data/<id>.json`
（8 个文件，`go:embed` 装载，`gen_export` 工具可校验/回写）——
数据与代码分离，新增/修订体系改 JSON 即可，不变量仍由门禁测试把关。

### 3.2 组件：一份结构，五份皮肤

组件 HTML 结构全体系统一（class 前缀 `ds-`），差异全部落在每体系生成的
CSS 变量与组件样式里：

```
ds-btn（primary/secondary/danger/text × small/normal/large）
ds-input、ds-switch、ds-checkbox、ds-radio、ds-select、ds-slider
ds-card、ds-tag、ds-badge、ds-avatar、ds-alert（info/success/warning/danger）
ds-progress、ds-navbar、ds-tabbar、ds-list、ds-dialog、ds-toast
```

- `design.StyleSheet(sys, theme) string`：由 Token 生成该体系的完整 CSS
  （`:root` 变量段 + 组件段）。
- `design.ComponentHTML(sys, compID, variant...) string`：渲染单个组件 HTML 片段。
- `design.Compose(sys, ids, opts)`：把若干组件拼成一张预览页
  （完整 HTML 文档，内嵌 StyleSheet + 局部排版样式），即画布节点内容。

### 3.5 体系管理（运行期可写）

内置体系来自 `go:embed`，但「用哪些体系」是用户态：画布浮窗「设计体系 · 管理」
与 MCP `design_system_manage` 共用同一套 `design` 管理函数。管理弹层 v2 是
960×720 两栏（左 360 搜索/过滤/列表，右 560 详情/编辑），见 DESIGN-SYSTEM-UI §13。

| 能力 | 行为 | 落点 |
|---|---|---|
| 停用 / 启用 | 只影响**选择面**：目录/搜索/预览/MCP 工具不再出现；已上画布的稿不回收 | `system-settings.json` 的 `disabled` |
| 编辑（内置） | 只改显示信息（name/vendor/description/style.summary），Token 不变；空字段保留现值，「恢复默认」清除覆盖 | `system-settings.json` 的 `overrides` |
| 编辑（自定义） | 改显示信息，或整体替换 JSON（校验 colors/type/radius 边界） | `custom-systems/<id>.json` |
| 新增 | 品牌派生：名称/厂商/结构基底/落地类型/主色/可选 ID → 10 阶色板重着色，其余 Token 继承基底 | `custom-systems/<id>.json` |
| 移除 | 仅自定义体系；内置体系返回 `system_builtin_protected`（请改为停用） | 删除文件 + 注册表 |
| 恢复默认 | 仅内置体系：清空 override 并重新启用 | 清 settings 条目 |

- `Builtin bool json:"-"` 标记来源；`SaveCustomSystem` 拒绝覆盖内置 ID，
  `LoadCustomSystems` 跳过与内置同 ID 的脏文件。
- `GetSystem` 对停用体系返回 false（预览/Token/组件等入口自然拒绝）；
  `Systems()` 只返回启用体系，`AllSystems()` 供管理面使用。
- 启动顺序：`LoadCustomSystems(dir)` → `LoadSystemSettings(dir)`（先注册再套用状态）。
- 设置写入用 tmp→rename；读失败/坏 JSON 回落空设置，不影响启动。

### 3.6 图标管理（运行期可写）

图标分两层：`icon_paths.go` 的内置图标（`go:generate` 同步画布 `icons.js`），
与 `<data>/custom-icons/*.json` 的自定义图标。画布工具条「图标库」与 MCP
`design_icon_manage` 共用同一套 `design` 函数；弹层 v1 见 DESIGN-SYSTEM-UI §14。

| 能力 | 行为 | 落点 |
|---|---|---|
| 停用 / 启用 | 只影响**选择面**：`Icons/SearchIcons/IconCatalog/design_icons` 不再返回；精灵与已有模板引用不变 | `icon-settings.json` 的 `disabled` |
| 编辑（内置） | 只改分组/别名；SVG 只读，「恢复默认」清除覆盖 | `icon-settings.json` 的 `overrides` |
| 编辑（自定义） | 分组/别名/SVG 正文都可改（重新校验并写回）；手改 SVG 会清掉 design | `custom-icons/<name>.json` |
| 新增 | 名称（kebab-case）+ 分组 + 别名 + 粘贴 SVG/路径片段；解析出 body 与 viewBox | `custom-icons/<name>.json` |
| 设计（新增 / 编辑） | 24 网格几何文档（`IconDoc`）→ 规范化 → 确定性 SVG 与 Body；自定义图标的 design 可反复打开编辑 | `custom-icons/<name>.json` 的 `design` |
| 设计（内置） | 内置图标只读；从 SVG 反推设计稿（`imported=true`），可「以它为起点」另存为自定义图标 | 只读 + 新建文件 |
| 移除 | 仅自定义图标；内置返回 `icon_builtin_protected` | 删除文件 + 注册表 |
| 恢复默认 | 仅内置图标：清空覆盖并重新启用 | 清 settings 条目 |

- `Icon` 增 `Builtin` 与 `ViewBox`；`RegisterIcon` 只注册内置图标（init），
  自定义图标走 `registerIconLocked(ic, false)`。
- 选择面与渲染面分开：`Icons/SearchIcons/IconCatalog` 只返回已启用图标；
  `GetIcon/HasIcon/IconSprite/IconRef/IconInline` 返回全部已注册图标，
  避免停用后旧模板里的 `{{icon:close}}` 渲染成空白。
- `parseIconSVG`：`<svg>` 外壳可省略；只允许 path/circle/rect/line/polyline/
  polygon/ellipse/g/defs/linearGradient/radialGradient/stop/clipPath；拒绝
  script/foreignObject/text/image/style/use/iframe/audio/video/embed/object、
  `on*`、`style`、外链 `href`/`url()`、`<!DOCTYPE`；≤ 64 KB；viewBox 必须四数。
- 启动顺序：`LoadCustomIcons(dir)` → `LoadIconSettings(dir)`（先注册再套用状态）；
  设置与图标文件均 tmp→rename 原子写。

### 3.7 图标设计文档（IconDoc）

图标库从「只能粘贴 SVG」扩到「能画图标」，关键在于把图形变成一份可校验、可还原的数据，
而不是又一份不可编辑的源码。实现：`internal/design/icondesign.go`。

```go
type IconDoc struct {
    Version     int
    Grid        float64          // 默认 24，只支持正方形 viewBox（8–64）
    StrokeWidth float64          // 默认 1.8（与 .ds-icon 对齐），0.5–8
    Cap, Join   string           // round | butt/square、round | miter/bevel
    Shapes      []IconShape
}

type IconShape struct {
    Type  string   // line | rect | circle | ellipse | polyline | polygon | path
    // 几何：x/y/width/height/radius、cx/cy/r/rx/ry、x1/y1/x2/y2、points、d
    DX, DY float64 // 整体平移（导入 path 后仍可拖动）
    Fill bool; Stroke *bool; Opacity, StrokeW float64; Hidden bool
}
```

| 规则 | 说明 |
|---|---|
| 单一渲染路径 | `NormalizeIconDoc → IconDocSVG / IconDocBody`；设计器预览、HTTP 落库、MCP 返回共用同一份几何语义，避免「画板好看、落库变形」 |
| 安全边界 | 复用 `parseIconSVG`：只允许基础图形/分组/渐变定义；path 只允许 SVG 命令与数字；拒绝脚本/文本/外链/事件；≤ 128 个图形 |
| 统一皮肤 | 根 `<g>` 固定 `fill=none stroke=currentColor stroke-width=1.8 linecap/linejoin=round`；单图形可 `fill=true`（currentColor 实心）、`stroke=false`、`opacity`、局部 `strokeWidth` |
| 坐标 | 允许轻微出血（-25%–125%），拒绝画到画板之外；线长/半径/宽高为 0 直接 `invalid_icon` |
| 可再编辑 | 自定义图标 JSON 增 `design`；`Icon.Designed` 标记；手改 SVG 时 `UpdateIcon` 清空 design，避免下次打开看到旧形状 |
| SVG 反推 | `ImportIconDoc` 只接受基础图形；支持顶层统一描边分组与 `translate` 位移；渐变/裁剪/嵌套样式/非正方形 viewBox 明确报错，让 UI 退回源码编辑 |
| 漏洞面 | 落库仍走 `parseIconSVG`（第二道门禁）；设计文档不是绕过 SVG 校验的后门 |

- 设计器 UI 规范见 DESIGN-SYSTEM-UI.md §15；HTTP：`GET /api/catalog/icons/{name}/design`，
  新增/编辑在 `POST/PUT` 的 `design` 字段；MCP：`design_icon_manage` 的 `design` 动作
  （文档 → SVG 预览、已有图标/SVG → 文档），`create/update` 可直接带 `design` 落库。

### 3.8 品牌 Logo（LogoDoc）

图标解决「工具符号」，Logo 解决「品牌标识」：标记（图标/自绘几何）+ 字标 + 副标
+ 三变体 + 安全空间/最小尺寸。实现：`internal/design/logodoc.go`、`logos_manage.go`。

```go
type LogoDoc struct {
    Brand, Tagline string
    Layout         string        // horizontal | stacked | mark | wordmark
    Mark           LogoMark      // kind=icon|shapes|none; icon / *IconDoc
    MarkSize, Gap  float64
    FontID         string; FontSize float64; Weight int
    TaglineSize, TaglineSpacing, TaglineGap float64
    TaglineWeight int
    LetterSpacing, ClearSpace float64
    Casing         string        // none | upper
    Color, Background string     // #RRGGBB / transparent
    WordmarkWidth, TaglineWidth float64 // 浏览器实测/估算字宽
}

type Logo struct {
    ID, Name, Note, System string
    Doc LogoDoc
    CreatedAt, UpdatedAt time.Time
}
```

| 规则 | 说明 |
|---|---|
| 布局 | 服务端 `LogoLayoutMetrics` 统一算尺寸：横排=标记+间距+字宽；竖排=标记+间距+文字块；纯标记/纯字标另算；横排标记对齐字标视觉中线（不再被副标拉低）；副标字距按 0.12em、行盒间距按 0.2em 自动补齐；四周安全空间 = `clearSpace × 标记高度` |
| 渲染 | `LogoSVG` 输出带 width/height/viewBox 的确定性 SVG；标记来自 `Icon.Body`/`IconDocBody`，字标保留 `<text>` + 字体栈 |
| 变体 | `positive` 品牌色/指定底；`inverse` 品牌色底 + 自动对比墨色；`mono` 单色（按底色黑/白） |
| 字宽 | 浏览器实测回填 `WordmarkWidth/TaglineWidth`；MCP 未提供时按 Inter 字形分档估算（并随字重微调），避免少算整块字宽导致右侧留白被吃掉 |
| 规范 | `LogoDocSpec`：最小宽/高（按「标记/字标 ≥16px」换算）、安全空间、三变体、字体授权、正/反形对比度警告 |
| 持久化 | `<data>/logos/<id>.json`（完整 Logo + LogoDoc + 时间）；tmp→rename；启动 `LoadLogos` |
| 降级 | 标记引用的自定义图标被删除时，加载会把 Logo 降级为纯字标资产而不是丢弃 |
| 安全 | 标记复用图标校验；字体必须在注册表；颜色只接受 `#RRGGBB` / transparent；尺寸/字重/布局白名单 |
| 交付 | SVG 附件导出、PNG 由浏览器 4× 光栅化；画布节点是自包含 SVG HTML，不回收已摆节点 |

- UI 规范见 DESIGN-SYSTEM-UI.md §16；MCP 为 `design_logo`（list/get/preview/create/update/remove/spec/export/place）。

## 4. 无限画布（internal/canvas + static/）

### 4.1 数据模型

```go
type Project struct {
    ID        string    `json:"id"`        // p-<ts>-<seq>
    Name      string    `json:"name"`      // 必填、同名去重
    Note      string    `json:"note,omitempty"`
    Canvas    *ProjectCanvas `json:"canvas,omitempty"` // nil = 自由画布（无边界）
    CreatedAt, UpdatedAt time.Time
}

type ProjectCanvas struct {
    Width, Height int    // 版式边界（320..8192）
    Ratio         string // 预设 ID（16:9 …）或 custom
}

type Node struct {
    ID        string   `json:"id"`        // n-<ts>-<seq>
    ProjectID string   `json:"project_id"` // 必填：必须指向已存在的项目
    Title     string   `json:"title"`
    System    string   `json:"system,omitempty"`
    Kind      string   `json:"kind"`      // screen|component|palette|note|frame
    HTML      string   `json:"html"`      // 完整预览文档（iframe srcdoc）
    Artboard  string   `json:"artboard,omitempty"`
    Width     int      `json:"width"`
    Height    int      `json:"height"`
    X, Y      float64  `json:"x"`         // 画布坐标（未缩放）
    Z         int      `json:"z"`
    Tags      []string `json:"tags,omitempty"`
    CreatedAt, UpdatedAt time.Time
}
```

`Store`：内存 map + 互斥锁；v4 分文件持久化 —— `canvas.json` 只存索引
（项目/节点元数据/连线），节点正文落 `nodes/<id>.html`（按脏标记写，
索引是提交点；正文写失败回退索引内联，整体自洽）；v1/v2/v3 装载时自动迁移。
`projects[].canvas` 是可选增量字段：旧文件没有该字段 = 自由画布，无需版本升级。
节点 HTML 由服务端（design 包）生成，画布 UI 不二次加工。

**持久化策略（P0 加固）**：

- 紧凑序列化（`json.Marshal`，缩进只让文件无谓膨胀 30%+）；
- 写盘三步：tmp 写入 → 旧主文件轮换进 `.bak`（更旧的进 `.bak2`）→ tmp 就位；
  任一步失败记入 `Store.lastPersistErr` 并打日志（`/api/health` 的
  `persist_error` 可见），不再静默吞错；内存态仍是唯一真相，下次变更自动重试；
- `OpenStore` 在主文件缺失或损坏时依次从 `.bak`/`.bak2` 降级恢复 ——
  「重命名三连」中断在中间态也不会把画布变成空库；
- 每次变更推进 `Store.Rev()` 并向订阅者广播（SSE 用），版本推进不依赖写盘成功。

**列表与正文分离（P0 加固）**：`GET /api/nodes` 默认剥掉 `html` 大字段
（`nodeMeta` 用空指针遮蔽嵌入字段的 `html` 键），只传元数据 + `html_rev`
（正文最近变更时间，`Store.Update` 只在 HTML 真变时推进）。客户端按
`html_rev` 决定要不要取正文/重载 iframe，按需走 `GET /api/nodes/{id}`；
首屏与切项目用 `?include=html` 一次拿全。

### 4.2 HTTP API（全部 `127.0.0.1`，Host 回环 + 写操作 Origin 同源）

所有请求要求 `Host` 是 `127.0.0.1` / `localhost` / `[::1]`（防 DNS rebinding）；
非 GET/HEAD 请求若带 `Origin`，必须与当前请求同源（回环 host、同端口、http）。
越界分别返回 403 `bad_host` / `bad_origin`。

| 方法/路径 | 说明 |
|---|---|
| `GET /` | 画布单页（embed.FS：index.html / tokens.css / canvas.css / icons.js / js/*.js（12 个职责模块）/ inspect.js） |
| `GET /api/health` | `{ok, server, node_count, project_count, data_dir, rev, persist_error?, time}`；`server`/`data_dir`/`rev` 供多实例探测与 SSE 对账 |
| `GET /api/projects` | 项目列表（含 `node_count` / `frame_count`） |
| `POST /api/projects` | 建项目 `{name, note?}`；空名 400、同名 409 |
| `GET /api/projects/{id}` | 单个项目（404 `unknown_project`） |
| `PUT /api/projects/{id}` | 改名/改备注 |
| `DELETE /api/projects/{id}` | 删除空项目；非空 409 `project_not_empty` |
| `POST /api/projects/{id}/pdf` | 项目设计文稿 PDF；无渲染器 501 `pdf_unavailable`，空项目 409 `empty_project`，渲染失败 502 `pdf_failed` |
| `GET /projects/{id}/print` | 只读设计文稿页（HTML）；`?print=1` 就绪后自动 `window.print()` |
| `GET /api/canvas/presets` | 画布比例预设表 + 合法尺寸区间（UI 菜单数据源） |
| `PUT /api/projects/{id}/canvas` | 设置画布版式 `{ratio}` / `{width,height}` / `{free:true}`；未知比例 400 `unknown_ratio`，尺寸非法 400 `bad_request` |
| `GET /api/nodes` | 节点列表；`?project=<id>` 过滤（未知项目 404），`?system=` 兼容过滤；**默认剥 html**，`?include=html` 带正文 |
| `GET /api/nodes/{id}` | 单节点完整数据（含 html 正文）；缺失 404 `not_found` |
| `POST /api/nodes` | 新建节点，`project` 必填（缺失 400 `project_required`） |
| `PUT /api/nodes/{id}` | 更新（位置/高度/标题等）；入参全部指针字段，区分「未传」与「显式置空」 |
| `DELETE /api/nodes/{id}` | 删除（级联删连线） |
| `POST /api/nodes/clear` | 清空**指定项目**，`project` 必填 |
| `POST /api/arrange` | `{group_by:"project"}` 按项目分行重排（全部视图用），返回 `{moved}` |
| `POST /api/layout` | 二维矩阵排版 `{project?,matrix,aliases?,gap?,align?,origin_x?,origin_y?,refit_frames?,dry_run?}` → `GridLayoutResult`（逐格坐标/未引用/分组框重算）；错误码 `matrix_*` |
| `POST /api/undo` / `POST /api/redo` | 撤销 / 重做最近一次画布内容操作 → `{done, description, undo_depth, redo_depth}`（历史 50 步，仅进程内存） |
| `GET /api/events` | SSE 变更推送：连接即推当前 `rev`，此后每次变更推 `change` 事件；15s 心跳 |
| `POST /api/capture` | 创建截图任务（tool 调用）→ `{taskID}` |
| `GET /api/tasks` | UI 长轮询领取任务（10s 内返回或超时空列表） |
| `POST /api/tasks/{id}/result` | UI 回传 PNG（base64 dataURL） |
| `GET /api/capture/{id}` | tool 取结果（长轮询，8s 超时 → 409 提示打开画布） |
| `GET /api/catalog/systems` | 已启用体系摘要（目录侧栏）；`?all=1` 返回含停用（管理面，需装配 Admin） |
| `GET /api/catalog/systems/{id}` | 体系详情（Token + 组件 + 守则 + builtin/disabled/overridden/primary） |
| `GET /api/catalog/systems/{id}/json` | 自定义体系完整 JSON（管理面高级编辑） |
| `GET /api/catalog/palette` | `?primary=#RRGGBB` → 10 阶派生色板（新增表单实时预览） |
| `POST /api/catalog/systems` | 新增（品牌派生）：`{name,vendor,family,base,primary,id?,description?}` |
| `PUT /api/catalog/systems/{id}` | 编辑：显示信息 `{name,vendor,description,summary}` 或自定义整体 `{json}` |
| `POST /api/catalog/systems/{id}/state` | `{disabled:true|false}` 停用/启用 |
| `POST /api/catalog/systems/{id}/reset` | 内置体系恢复默认显示信息并启用 |
| `DELETE /api/catalog/systems/{id}` | 移除自定义体系；内置 409 `system_builtin_protected` |
| `GET /api/catalog/icons` | 全部图标摘要（含停用/自定义，管理面，需装配 `IconAdmin`） |
| `GET /api/catalog/icons/{name}` | 图标详情（summary + 归一化 SVG 源码；有 design 时附带几何文档） |
| `GET /api/catalog/icons/{name}/design` | 设计器上下文：`{design, imported, builtin, designed, editable, group, tags}` |
| `POST /api/catalog/icons` | 新增自定义图标 `{name,group?,tags?,svg?,design?}`（design 优先，渲染成 SVG 落库） |
| `PUT /api/catalog/icons/{name}` | 编辑 `{group?,tags?,svg?,design?}`；内置传 `svg`/`design` → 409；手改 SVG 清空 design |
| `POST /api/catalog/icons/{name}/state` | `{disabled:true\|false}` 停用/启用 |
| `POST /api/catalog/icons/{name}/reset` | 内置图标恢复默认分组/别名并启用 |
| `DELETE /api/catalog/icons/{name}` | 移除自定义图标；内置 409 `icon_builtin_protected` |
| `GET /api/catalog/fonts` | 字体注册表（Logo 字体选择/授权标签） |
| `GET /api/catalog/logos` | Logo 摘要（含正形 SVG） |
| `GET /api/catalog/logos/{id}` | Logo 详情（doc + 三变体 + spec + 尺寸） |
| `POST /api/catalog/logos` | 新增 `{name?,note?,system?,doc}` |
| `PUT /api/catalog/logos/{id}` | 全量更新（Name 空沿用，Note/System 全量替换） |
| `DELETE /api/catalog/logos/{id}` | 移除 Logo 资产 |
| `GET /api/catalog/logos/{id}/export?variant=` | 附件下载 SVG |
| `GET /api/catalog/logos/{id}/canvas?variant=` | 自包含 HTML + 宽高（摆画布） |
| `POST /api/catalog/preview` | 生成组件预览节点 `{project,system,components[],theme,title?,artboard?}` |

### 4.3 截图链路（无 CDP 方案）

```
MCP canvas_screenshot ─► POST /api/capture ─► 任务入队
   UI 轮询领任务 ─► 把目标节点 HTML 注入离屏 <iframe>
   ─► SVG <foreignObject> 序列化 ─► <canvas> 绘制 ─► PNG dataURL
   ─► POST /api/tasks/{id}/result ─► tool 长轮询取回 ─► ImageContent
```

预览内容是纯 CSS（无外链图片/字体），`foreignObject` 渲染安全且不失真。
**内容边界（迭代 2）**：所有入库节点 HTML 在 `Store.Add/Update/loadAll`
统一注入 CSP（`internal/canvas/sanitize.go`：`default-src 'none';
style-src 'unsafe-inline'; img-src data:; font-src data:`）—— `canvas_add`
塞入的外链 `<img>`/样式表会被浏览器阻断，跨域资源不再污染光栅化 canvas
（改前一张外链图让整张截图失败）；内联样式不受影响。不做字符串手术剥
`<script>`/改写 `src`：script 本就被 sandbox（无 allow-scripts）挡住，
外链被 CSP 挡住，正则改写 HTML 易碎。
8 秒内没有已打开的画布领取任务 → 返回错误并提示先打开画布 URL。

### 4.4 画布 UI（vanilla JS，无构建步骤）

- 交互：空白处拖拽平移；滚轮/触控板缩放（以光标为中心）；节点头部拖拽移动；
  点击选中 → 右侧检查器；Del 删除；`F` 适配全部节点；`0` 画布居中（见下）。
  **空格 = 临时平移模式**（设计稿工具的通用手势）：按住空格后光标全画布变抓手，
  在任意位置（含卡片正文、检查模式的 iframe 上）按住左键拖动都是平移画布，
  空格 + 滚轮同样缩放；松开空格恢复。实现在 `js/keyboard.js`（按下/松开 + 失焦兜底）
  → `state.setSpacePan()`（唯一开关，切 `body.space-pan`）→ `js/nodes.js` 在 **pointerdown
  捕获阶段**接管平移（节点层的选中/拖动收不到事件），`canvas.css` 负责光标，并在空格模式
  下把 `.node__body iframe` 的 `pointer-events` 关掉（否则卡片正文上拖不动）。
- **画布控制组**（工具条最左）：
  - 工具条按钮**只显示图标**，名称与当前值走 `data-tip` 伪元素 tooltip（原生 `title`
    延迟约 1s 且样式不可控）；按钮同时写 `aria-label`，键盘聚焦也能看到提示。
    下拉展开时（`aria-expanded="true"`）隐藏触发按钮的 tooltip —— 两者都在按钮下方，
    否则气泡会压住菜单前几行。
  - `选择画布`：`全部项目 / 项目` 下拉，每行显示该项目版式与稿数；切换即换作用域。
  - `修改比例`：自由画布 + 8 个比例预设 + 自定义宽高；落库为项目 `canvas` 字段，
    对应 MCP `project_canvas`。未选项目时按钮禁用（画布是项目属性）。
  - `居中展示`：目标矩形 = 单画布聚焦节点 > 项目版式 > 全部节点包围盒；
    对齐到「左侧浮窗右侧、工具条下方、检查器左侧」的可见区中心，放不下时缩放到刚好放下。
  - 纸张层 `#canvas-paper`（世界坐标，z-index 低于连线/节点，`pointer-events:none`）：
    只作版式参考，不裁剪、不限制拖拽；`body.mode-solo` 时隐藏。
- **左侧双浮窗**（`#left-dock`，两块独立卡片，分别可收起）：
  - `#project-panel`：**项目树**（`全部` + 计数 + `⋯` / `＋ 新建项目 ⇧N` / 搜索 /
    文件夹行 + 计数），参照设计稿工具的分组列表。
  - `#system-panel`：**设计体系清单**，点开看 Token 摘要与组件列表，可一键「添加预览卡」。
  - 收起只隐藏 `.dock-body`，标题条始终留在屏内（不存在「收起来拉不回来」的入口问题）；
    状态分别写 `adago.projCollapsed` / `adago.sysCollapsed`，互不牵连。
  - `S.project === ""` 表示「全部」，否则为单项目作用域。
- **全部视图**：一次渲染所有项目的节点，按项目分行并在行首打橙色分组标签
  （`#group-labels`，世界坐标、随拖动更新、按 1/scale 反向缩放保证可读）。
  进入时若检测到项目包围盒相交，自动调 `POST /api/arrange {group_by:"project"}`
  排一次（行首留 220px 标签位），之后仍是自由画布，可拖可连。
- **单画布聚焦**（双击项目树子项 / 双击卡片标题栏）：`S.solo = nodeID`。
  不改数据、不改作用域，只给其它节点加 `.solo-hidden`（轮询新增节点同样处理），
  再让 `fitView()` 只算这一张稿（放大上限 1.6×、留白 48px、按「左侧浮窗右侧 +
  工具条下方」的可见区居中）。`#edges` / `#group-labels` / 检查器一并收起，
  但 `#rel-layer` **必须保留**：检查模式里同一张卡内 A↔B 的间距/对齐标注就画在
  这一层，隐藏它会出现「选了两块却量不出距离」。顶部 `#solo-bar` 显示标题与
  所属项目，树里对应子项高亮。
  `Esc` / 双击空白 / 返回按钮退出；`resetCanvas()`（切项目、删项目）与被聚焦
  节点被删除时自动退出。**单击子项延后 220ms 执行**，双击到来即取消 ——
  否则两次 click 会先触发两次 `switchProject`，和双击的切作用域竞态。
- 切项目 = 换一块画布：先清掉当前渲染的节点，再按 `?project=` 重新拉取；
  当前项目记在 localStorage。「项目管理」面板（`#proj-modal`）承担新建 / 重命名 /
  删除 / 切换四件事，行内展示节点数、分组框数、画布版式、更新时间与 ID。
- 渲染：每节点一个 `sandbox="allow-same-origin"` 的 iframe（srcdoc），
  按 `Scale` 用 CSS transform 缩放。
- 同步：本地操作即时生效 + SSE 推送（`GET /api/events`，150ms 合帧后拉一次
  元数据列表）+ 2s 轮询兜底；列表已剥 HTML，轮询只传元数据 + `html_rev`，
  正文按需从 `GET /api/nodes/{id}` 取（见 §4.1「列表与正文分离」）。

#### 拖动与渲染性能（对齐问题 4）

踩过的坑与对策：

| 现象 | 根因 | 对策 |
|---|---|---|
| 拖动时节点「粘住」 | 光标进入 iframe 后，父页面收不到 `mousemove`（iframe 内事件不冒泡）| `.node__body iframe{pointer-events:none}`；检查模式反向放开 |
| 掉帧 | 每次 mousemove 全量重建连线 SVG | 元素池化 + 脏边增量 + rAF 合帧 |
| 掉帧 | `left/top` 每帧触发 layout，iframe 表面重新光栅化 | `translate3d` + `will-change` + `contain:layout paint` |
| 发虚 | `.node.dragging{opacity:.92}` 让 iframe 每帧重新混合 | 去掉 opacity，用阴影/`z-index` 表达拖动态 |
| 经过面板时骤降 | 固定面板的 `backdrop-filter: blur` 每帧重算 | `body.is-dragging` 时关闭 blur |
| 松手闪一下 | PUT 丢弃回包 → 本地 `updated_at` 陈旧 → 轮询误判 → 重设 srcdoc | 用回包覆盖本地节点；重载判定改为比对 `html` |

#### 检查模式（对齐问题 6）

两层职责分离：

```
卡片内（各自 iframe 的 .dsx-layer，视口坐标）  →  元素边框 / A B 角标 / 到画板距离
卡片间（父页面 #rel-layer，世界坐标）          →  间距线 / 对齐虚线 / 包含重叠 / 尺寸差
```

- 状态机：`idle → anchor → (hover 临时 B | 点击固定 B)`；第三个元素使锚点前移（连续对比），
  `Shift` 强制替换 B，`Esc` 逐级退出。原来的「`Alt` 悬停临时对照」已并入
  **点选 + hover**：定 A 后移入谁就和谁比，不需要按键或第二次点击；
  固定 B 后 hover 只刷新信息，不再改对比对象。
- 悬停标注：`nameChip` 出元素名胶囊；`hoverGaps` 取最近两个兄弟的间距画
  `dsx-line` + `dsx-label`（参考图的 `35px` 语义）。有锚点时让位给 A↔B 标注，
  避免两套线在同一张卡里打架。
- 世界坐标：`节点 x/y + 元素在 iframe 视口内的坐标`（`getBoundingClientRect` 已含滚动），
  与画布缩放/平移解耦，因此跨卡片也能连线。
- 标注层按 `data-role`（hover / sel）分区，清悬停只清那一张卡的 hover 分区，
  绝不误清已选中的标注。
- **坐标字段别混用**：`localRect()` 返回 `{x,y,w,h}`，`getBoundingClientRect()`
  返回 `{left,top,right,bottom,width,height}`。`hoverGaps` 早期按后者取值，
  所有比较都变成 `undefined < undefined` → 间距标注**静默消失、不抛异常**。
  现在函数入口显式拆成 `L/T/R/B`，只有兄弟节点才读 DOMRect。
- 检查器面板带 `panelGen` 代际号：`ensureCatalog` 是异步的，hover 又高频，
  旧请求回来时若代际已变就丢弃结果，避免面板显示过期元素。
- 代码按职责拆为 `static/js/` 下的 ES Modules（state/view/nodes/geometry/edges/keyboard/
  sync/projects/panels/catalog/capture/dock/ui/net/bus/icons-bridge + 入口 main，最大 340 行），
  检查模式独立在 `static/inspect.js`（全局契约与拆分理由见 IMPROVEMENTS §11）。
  **模块图门禁**（`internal/canvas/module_graph_test.go`）：具名 import 必须是对面真实导出、
  `js/**` 每个模块都必须从 `main.js` 可达（`keyboard.js` 这类纯副作用模块要显式 `import "…"`，
  漏挂就会静默失效），以及「调用了跨模块导出名却没导入」的兜底扫描 —— 这三类错误浏览器只在
  运行时抛 `ReferenceError`，Go 侧测试与 `go vet` 都看不见（项目树点不开、画布拖不动就是它）。

#### 界面设计系统（画布工具蒙皮）

工具条、双浮窗、检查器、弹层与空态的**颜色/字号/圆角/间距/层级**只来自
`static/tokens.css` 的 `--ui-*` 令牌；规范、审计与验收细则见
[DESIGN-SYSTEM-UI.md](DESIGN-SYSTEM-UI.md)。要点：

- **单色品牌**：纸面 `#EDE8DC` / 墨纸 `#14151A`，品牌就是墨本身（浅色墨底纸字，
  深色纸底墨字）。彩色只留给状态（success/warn/danger，成对 soft+ink）与
  检查标注的数据编码色（A 蓝 / B 红）。预览卡是页面里唯一的彩色源。
- **缺省主题是纸面（light）**：`-theme` 参数落到 `Server.Theme`，`GET /` 把
  `index.html` 里的 `data-theme="__ADAGO_THEME__"` 占位替换成实际主题；
  用户点「切换界面主题」写 `localStorage adago.theme`，页面 bootstrap 在样式表之前应用（无白闪）。
- **分层令牌**（`tokens.css` 明暗两套齐全）：
  面 `canvas/surface/elevated/subtle`、线 `line/line-strong`、字 `ink/ink-2/ink-3`、
  品牌 `brand/on-brand/brand-soft`、状态成对、`focus`、`scrim`、三级 `shadow`；
  标尺 `space-1..16`（偶数网格）、`radius-xs..full`（7 档取代原 13 种）、
  `text-xs..xl`（**废止 8px 与 10px**）、`z-paper..drag`（取代 10 个魔法数）。
- **布局常量单源**：`--ui-gutter` / `--ui-dock-w` / `--ui-inspector-w` / `--ui-top-safe` /
  `--ui-node-head-h` 由 JS 用 `getComputedStyle` 读（`tokenPx()`），
  `leftDockWidth()` / `visibleRect()` / `fitView()` 不再复制 292/288/296/148 这些副本。
- **交互组件**：原生 `prompt()/confirm()` 全部换成 `uiAsk()/uiConfirm()` 体系弹层
  （点外关闭 / Esc / Tab 陷阱 / 焦点归还）；toast 普通 2.4s、错误 4.2s，
  `role=status|alert` + `aria-live`；全局 `:focus-visible` 兜底 + `prefers-reduced-motion`。
- **截图跟随主题**：`rasterize()` 与画布导出从令牌取底色/连线/标签色，
  不再写死 `#7c5cff/#16171d`（浅色主题不再导出深色连线）。

机器门禁在 `internal/canvas/ui_tokens_test.go`：令牌完整性、明暗对比度 ≥4.5、
`canvas.css` 零原始色值/零字号圆角字面、JS 零色值与零原生对话框、`tokens.css` 先于 `canvas.css`。

#### 滚动条（视觉一致性）

面板与预览文档各有一套规则，但视觉统一为「透明轨道 + 悬浮细滑块」：

```css
*{scrollbar-width:thin;
  scrollbar-color:color-mix(in srgb,var(--ui-ink-3) 34%,transparent) transparent}
::-webkit-scrollbar{width:10px;height:10px}
::-webkit-scrollbar-track{background:transparent}
::-webkit-scrollbar-thumb{background:color-mix(in srgb,var(--ui-ink-3) 30%,transparent);
  border-radius:999px;border:2px solid transparent;background-clip:padding-box}
```

- 10px 是**命中区**，2px 透明边框内缩后视觉宽度约 6px，既细又好抓；
- 轨道透明，避免深色主题下出现一条高对比灰带；
- 滑块色取自 `--ui-ink-3` 而不是旧的 `--fg2`，与文字色阶同源；
- 预览文档（iframe 内部）单独注入一份，用 `--ds-color-text-3` 着色，
  与所在体系主题一致，且不会挤占版心宽度。

### 4.5 项目作用域与不变量

「先建项目、再加设计稿」不是 UI 约定，而是**数据层不变量**：

| 不变量 | 落点 | 违反时的错误 |
|---|---|---|
| 节点必须有 `project_id`，且项目已存在 | `Store.Add`（唯一写入入口） | `project_required` / `unknown_project` |
| 清空只能按项目清 | `Store.Clear(projectID)` | `project_required` |
| 连线两端必须同项目 | `Store.AddEdge` | `edge_cross_project` |
| 项目非空不可删 | `Store.RemoveProject` | `project_not_empty` |
| 自动排版只在项目内计算 | `autoPositionLocked(projectID, …)` | —（各项目从 (80,80) 起） |
| 画布宽高必须成对、在 320..8192，比例预设合法 | `Store.SetProjectCanvas` | `bad_request` / `unknown_ratio` |
| 恢复快照不跨已删项目 | `RestoreLastClear` | 跳过该项目节点 |

为什么拦在 `Store` 而不是 handler：节点有两条写入路径（HTTP 直连 / MCP 工具），
只有数据层能同时覆盖；handler 层只负责把哨兵错误翻译成稳定错误码 + 提示。

**迁移**：v1（裸数组）与 v2（无 projects）在 `loadAll` 里统一处理 ——
无 `project_id` 的节点归入固定项目 `p-default`「默认项目（历史数据）」；
项目已被删但节点残留的，也一并归入，避免出现无主设计稿。
这是唯一的自动建项目场景，只为不丢历史数据，新写入仍然严格校验。

### 4.6 原生窗口壳（internal/native）

`serve` 的缺省形态：一枚 mygo 窗口，内嵌 WebView 指向本进程的 `/?embed=native`。
壳只画「窗口最外一圈」，画布交互全部留在页面里（设计稿：画布项目
「adago-design · 原生内嵌窗口设计图」）。

```
┌ mygo 窗口 ─────────────────────────────────────────────┐
│ 标题条 40：身份 · 作用域回显 · MCP 胶囊 · 动作 · 窗口按钮 │
│ ┌ WebView2：/?embed=native ───────────────────────────┐ │
│ │ 画布页（工具条 / 双浮窗 / 节点 / 检查器 / 截图任务）  │ │
│ └─────────────────────────────────────────────────────┘ │
│ 状态条 26：服务地址 · 数据目录 · 计数 · rev · 持久化       │
└────────────────────────────────────────────────────────┘
```

| 关注点 | 实现 |
|---|---|
| 窗口 | `mygo.NewWindow`（`TitleBarHidden`、标题条 40、最小 1040×640） |
| 内嵌页 | `win.NewWebView({URL: base + "/?embed=native"})` + `ui.WebView`；不描边不内缩 |
| 标题条 | `ui.Row(...).DragWindow()`；`c.TitleBar().Right` 给系统窗口按钮留位 |
| 状态条 | `/api/health` 每 2s 拉一次：服务/数据/项目数/稿数/rev/`persist_error` |
| 作用域 | 页面每秒把 `data-scope` / `data-scope-count` / `data-project-count` / `data-node-count` 写到 `<html>`；壳 `Page.Eval` 读取并同步窗口标题 |
| 主题 | 壳 `ui.Theme` + 页面 `localStorage.adago.theme` / `data-theme` 同时切换 |
| 生命周期 | 启动卡（DOMReady 前）→ 就绪 → 页面故障（自动重试 1 次）/ 实例占用 |
| 二次启动 | mygo 单实例锁（锁名 = 应用名@数据目录哈希）→ 唤起并 `Focus` |
| 自动拉起 | `Deps.OpenCanvas` 注入：原生模式先 `Shell.Focus()`，失败再退浏览器 |
| 窗口记忆 | `<data>/window.json`（宽高/位置/最大化/主题），`OnClose` 与 700ms 防抖写盘 |
| 托盘 | 显示/隐藏窗口、在浏览器打开、复制 MCP 配置、打开数据目录、重载、退出 |
| 快捷键 | 菜单加速器：Ctrl+R、Ctrl+Shift+I、F11、Ctrl+Shift+L、Ctrl+Shift+O、Ctrl+Q |

**页面契约（唯一差异）**：`?embed=native` 时 `index.html` 在样式前给
`<html>` 加 `data-embed="native"`，`canvas.css` 隐藏 `.tb-brand` 与 `#btn-theme`
（身份与主题归原生层）；`js/native.js` 回写 dataset 与 `document.title`。
浏览器模式零变化，门禁在 `embed_test.go`。

**失败与回退**：WebView2 不可用 / 页面加载失败 → 故障卡（三个出口：重载、
开发者工具、浏览器）；`-browser` 或 `ADAGO_DESIGN_UI=browser` 回到旧路径，
数据格式与 HTTP API 完全不变。

### 4.7 项目设计文稿（PDF）

单项目导出为多页 PDF 设计文稿，完整设计见
[DESIGN-PDF-EXPORT.md](DESIGN-PDF-EXPORT.md)，设计稿见 `.design/pdf-export/`。核心链路：

```
项目 ⋯ / 项目管理行 PDF
   └─(原生) POST /api/projects/{id}/pdf
              └─ handleProjectPDF：校验 → 过滤 frame → PrintOrientation
                    └─ native.Shell.PrintPDF：隐藏窗口加载 /projects/{id}/print
                          └─ 等 data-print-ready → WebView2 PrintToPDF(A4, 方向)
              └─ 200 application/pdf → 前端 Blob 下载
   └─(浏览器) GET /projects/{id}/print?print=1 → window.print() → 另存为 PDF
```

| 关注点 | 实现 |
|---|---|
| 文稿生成 | `canvas.PrintDocument`：封面 / 概览 / 设计索引 / 逐稿页；纯函数，可单测 |
| 收录 | `PrintableNodes`：跳 frame，按画布位置行优先排序（64px 行桶 + X） |
| 纸张 | `PrintOrientation`：竖稿不少于横稿 → A4 纵向，否则横向；平票取纵向 |
| 分页 | 每页 `.sheet` 固定页面盒 + `break-after:page`；索引按 14/18 行分页 |
| 缩放 | `scale = min(框宽/稿宽, 框高/稿高, 1.0)`；iframe 内仍按原画板排版 |
| 安全 | 标题/备注/正文全部转义；正文仅作 `srcdoc`；iframe sandbox + 既有 CSP |
| 原生渲染 | `internal/native/print.go`：Hidden + SkipTaskbar 窗口、20s 就绪轮询、`PrintToPDF(Background:true, Margins:0)`、`pdfMu` 串行、defer 关窗 |
| 装配 | `app.WithPDFPrinter` 注入 `canvas.Server.PDF`：`serve`/`mcp -window` 有，`serve -browser`/`mcp` 无 |
| 前端 | `js/project-pdf.js`：原生 POST 下载 / 浏览器打印页；`toastStay` 常驻反馈 |
| 错误码 | `empty_project` / `pdf_unavailable` / `pdf_failed`（+ 沿用 `unknown_project`） |

真机验证（2026-11-16）：混排项目 A4 纵向 5 页 616 KB（约 1.7s），桌面项目 A4
横向 4 页 369 KB；PDF 中文可复制可搜索；空项目 / 只有分组框均 409。

### 4.8 二维矩阵排版（matrix layout，`canvas_layout` / `POST /api/layout`）

**动机**：坐标是画布上最贵的模型输入。让 Agent 自己排一张稿要读尺寸、心算列宽/
行高、再逐个 `canvas_move`；错一个数就整行错位重来。矩阵排版把「排版意图」
压缩成行 × 列的表 —— Agent 只决定谁挨着谁、谁跨几格，尺寸推导交给引擎。

**编码**（`internal/canvas/matrix.go`）：

| 维度 | 规则 |
|---|---|
| 写法 | 二维数组 `[["a","a","b"]]`（格子可直接写数字序号 `[1,1,2]`，`1`/`1.0` 归一）；行数组 `["a a b","c c b"]`；多行文本（`\n` 分行，空白或竖线分列，含空格 token 用双引号，全角引号等价）。`Matrix.UnmarshalJSON` 三种都收 |
| 空位 | `""` / `-` / `.` / `_` / `0` / `·`。序号从 1 开始，所以 `0` 可以安全表示空格 |
| 跨格 | 同一 token 出现在相邻格 → 合并成区域，必须连续填满矩形（CSS `grid-template-areas` 语义）；L 形/对角线重复 → `matrix_span` |
| token 解析 | `aliases` 别名 → 节点 ID → 标题精确（先大小写敏感、再忽略）→ 标题唯一包含 → 序号（项目内按 `CreatedAt` 升序、含分组框） |
| 项目 | 一次只排一个项目；`project` 为空且画布上只有一个项目的节点时自动推断，跨多项目 → `project_required` |

**算法**（`Store.ApplyGridLayout`，全程单锁、一次落盘）：

1. 规范化矩阵：短行补空、校验尺寸上限（200 行 / 64 列 / 4000 格）。
2. 解析每个 token → 区域；同一节点被两个 token 引用 → `matrix_duplicate`。
3. 列宽/行高：单行/单列区域先定基准；跨格区域按「区域可用宽度 = 列宽和 + 间距 × (span−1)」
   摊开缺口（迭代到收敛）。**只改坐标，不改节点宽高** —— 预览尺寸是画板契约，
   改宽高会破版。
4. 原点：`origin_x/y` 显式优先，否则取被引用节点最小 X/Y（排版不会整块飞走）。
5. 落点：网格前缀和 + `align`（start/center/end）偏移，坐标保留 2 位小数。
6. 分组框跟随：未被矩阵引用的 `KindFrame` 按成员新包围盒重算，沿用原框相对成员的
   外扩量（内边距/标题高度不丢）；嵌套框按 `CreatedAt` 升序处理，父框能看到子框新坐标。
7. 落库：整次排版压**一条** `undoEntry`（前后副本闭包）；几何完全没变则不写盘、不入历史（幂等）。
8. `dry_run` 只算不落库，但同样返回逐格坐标与未引用列表，便于 Agent 先核对。

**错误码**：`matrix_empty` / `matrix_parse` / `matrix_too_large` / `matrix_span` /
`matrix_ref` / `matrix_ambiguous` / `matrix_duplicate`；跨多项目复用
`project_required`，项目无稿复用 `empty_project`。`matrix_ref` 的错误文案会列出现有节点
（序号 + 标题 + ID），让模型自纠而不是重试猜。

## 5. MCP 工具（internal/mcp）
SDK：`github.com/mark3labs/mcp-go v0.52.0`（与 mem-go 一致）。
服务器名 `adago-design`；Instructions 指引：先 `design_systems` 再
`design_tokens`/`design_components`，产出用 `design_preview`（`addToCanvas`）
或 `canvas_add` 摆放，`canvas_screenshot` 回看效果。

| 工具 | 入参要点 | 出参 |
|---|---|---|
| `project_create` | `name`（必填、同名拒绝）、`note?` | 项目（含 ID）+ 「下一步带 project」提示 |
| `project_list` | — | 项目列表（含节点计数、更新时间） |
| `project_remove` | `id`, `confirm=true` | 删除结果；非空项目拒绝 |
| `project_canvas` | `project`, `ratio?` 或 `width?/height?`, `free?` | 项目（含 `canvas`）+ 可选预设清单 |
| `design_artboard` | `artboard?`, `family?` | 画板清单或单个 `ArtboardSpec`（含 `contract` 契约文本） |
| `design_fonts` | `script?=latin/hans/mono` | 字体清单（含授权标记）+ 默认栈 + 授权策略 |
| `design_icons` | `query?`, `group?`, `format?=sprite/inline` | 图标清单（名字/分组/别名/HTML；内置 + 自定义，停用隐藏） |
| `design_systems` | — | 体系清单（id/名称/风格要点/主题/组件数/默认画板） |
| `design_tokens` | `system`, `theme?=light`, `category?=all/color/type/spacing/radius/shadow/motion`, `brief?` | Token 全量或分类；`brief`（仅 all）精简视图：关键语义色的值、字阶 size/weight、间距/圆角阶梯，省略阴影/动效/变体 |
| `design_components` | `system`, `component?`（单个则含 HTML 片段） | 组件清单/详情/用法守则 |
| `design_search` | `query` | 跨体系命中清单（体系/组件/Token） |
| `design_preview` | `system`, `components[]`, `title?`, `theme?=light`, `artboard?`, `addToCanvas?=true`, `tags?` | HTML 文档（路径+节选）、节点 ID、画板 ID、画布 URL |
| `design_screen` | `system`, `template?=login/settings/feed/profile`, `theme?`, `app_name?`, `artboard?`, `addToCanvas?=true` | 整页预览 HTML、节点 ID、用到组件 |
| `design_compare` | `system_a`, `system_b`, `theme?`, `addToCanvas?=false` | 双体系 Token diff（颜色/字型/间距/圆角/阴影/动效）+ 可选对比板节点 |
| `canvas_add` | `title`, `html`, `artboard?`, `width?`, `height?`, `x?`, `y?`, `kind?=note`, `tags?` | 节点 ID + 画布 URL（给出画板时宽高取画板） |
| `canvas_list` | `system?`, `tag?` | 节点摘要列表（含 x/y/w/h） |
| `canvas_move` | `id`, `x`, `y` | 更新后节点 |
| `canvas_remove` | `id` | 删除确认 |
| `canvas_arrange` | `columns?`（默认 sqrt 取整，1-8） | 按「体系分组→网格」自动排版结果 |
| `canvas_layout` | `matrix`（二维数组/行数组/多行文本）, `project?`, `aliases?`, `gap?`, `align?`, `origin_x/y?`, `refit_frames?`, `dry_run?` | 二维矩阵排版结果：逐格 token/节点/跨格/坐标、未引用节点、分组框重算 |
| `canvas_clear` | `confirm=true` | 清空数量（保留内存快照） |
| `canvas_undo` / `canvas_redo` | — | 撤销 / 重做最近一次画布内容操作（描述 + 剩余深度；无操作返回 `nothing_to_undo|redo`） |
| `canvas_restore` | — | 恢复最近一次清空的节点 |
| `canvas_export` | `title?` | 全画布独立 HTML 板文件路径 |
| `canvas_screenshot` | `nodeID?`（空=全画布）, `scale?=1` | `ImageContent`（PNG）；超时且 `AutoOpen` 时自动拉起画布重试一次（原生窗口先聚焦、无窗口退浏览器；每进程一次，测试/CI 关闭） |
| `canvas_url` | — | 画布访问地址与打开方式 |
| `design_derive` | `primary`(#RRGGBB), `name`, `base_system`, `addToCanvas?=true` | 10 阶品牌色板 + 派生体系（持久化注册）+ 色板节点 |
| `design_register` | `name`, `tokens_json`, `dark_json?`, `base_system?` | 自定义体系注册（结构兜底 + 持久化） |
| `design_system_manage` | `action`(list/create/update/disable/enable/remove/reset), `id?`, `name?`, `vendor?`, `family?`, `base?`, `primary?`, `description?`, `summary?`, `json?` | 体系管理：停用只影响选择面；内置可停用/改显示信息不可删；自定义可整体改 JSON/移除 |
| `design_icon_manage` | `action`(list/design/create/update/disable/enable/remove/reset), `name?`, `group?`, `tags?`, `svg?`, `design?`, `query?` | 图标管理与设计：`design` 动作把几何文档渲染成确定性 SVG（也可从 name/svg 反推）；create/update 可带 `design`；停用只影响 `design_icons`/检索；内置可停用/改分组别名、SVG 只读不可删（可另存） |
| `design_logo` | `action`(list/get/preview/create/update/remove/spec/export/place), `id?`, `name?`, `note?`, `system?`, `doc?`, `brand?`, `tagline?`, `markIcon?`, `layout?`, `font?`, `weight?`, `color?`, `background?`, `markSize?`, `fontSize?`, `gap?`, `letterSpacing?`, `taglineSize?`, `taglineWeight?`, `taglineSpacing?`, `taglineGap?`, `clearSpace?`, `variant?`, `project?`, `addToCanvas?` | 品牌 Logo：flat 字段或 LogoDoc；preview 返回三变体 SVG + 规范；create 可自动摆画布；spec 安全空间/最小宽度/字体授权；export 写 SVG 文件；place 摆已有 Logo |
| `design_audit` | `system`（体系走查）, `theme?`, `addToCanvas?=true`；或 `nodeID`（节点级走查，优先） | 体系级：WCAG 对比度/字号/阶梯走查评分 + 报告节点；节点级：外链资源 / 图标与符号 / 尺寸契约 / 字体授权（`AuditNodeHTML`） |
| `canvas_connect` | `from`, `to`, `label?` | 节点间贝塞尔连线（SVG，持久化） |
| `canvas_group` | `title`, `node_ids[]`, `padding?` | 分组框（垫底虚线框，自动包住成员） |

### 3.3 屏幕模板（design_screen）

| 模板 | 结构 |
|---|---|
| `login` | 居中卡片：品牌块 + 账号/密码 + 记住我 + 主操作 + 注册链接 |
| `settings` | 导航栏 + 开关分组 ×3 + 列表分组 ×4 + 底部标签栏 |
| `feed` | 导航栏 + 媒体卡片 ×2（渐变占位图/标题/操作行） + 底部标签栏 |
| `profile` | 头像头部 + 统计行 + 列表 ×3 + 底部标签栏 |

### 3.4 规范层：画板 / 字体 / 图标

这三者是「设计前置约束」，各一个注册表 + 一个 MCP 查询工具。
共同设计原则：**数据在 `internal/design`，由 `buildDoc` 内联进每份文档**——
因为预览是 `srcdoc` 文档、截图走 `foreignObject` 序列化，任何外链资源都不可靠。

#### (1) 画板 `artboard.go`（对齐问题 2）

```go
type Artboard struct {
    ID, Name, Family        string
    Width, Height           int  // @1x 逻辑像素
    StatusBar, SafeTop, SafeBottom, NavBar, TabBar int
    Columns, Margin, Gutter int
    MaxContent              int  // 内容区上限（Web 用）
    DPR                     []int
}
type ArtboardSpec struct {  // 推导值 = 尺寸契约
    Artboard
    ContentWidth, BodyHeight, ContentHeight int
    ExportSizes []string  // ["@2x 786×1704", …]
    Contract    string    // 给人/Agent 读的一段话
}
```

- 8 块：`iphone-15`(393×852) / `iphone-se`(375×667) / `android-360` / `mp-wx`(375×812) /
  `ipad-768` / `web-1280` / `web-1440` / `desktop-app`。
- **命名**：`canvas.KindFrame` 已是「画布分组框」，画板一律叫 `Artboard`，不要复用 Frame。
- `ResolveArtboard(id, family)`：显式 ID 优先，否则按 family 取默认（全仓唯一默认来源）。
- `PageCSS(a)` 输出 `--ds-ab-*` 变量，`.ds-page` 用它取宽度与内边距（不再写死 560px）。
- 高度策略：组件预览由客户端实测 `.ds-page` 高度回写（`Node.AutoHeight`）；
  整页模板直接取 `BodyHeight`，一张卡 = 一块画板。

#### (2) 字体 `fonts.go`（对齐问题 3）

```go
type FontSpec struct {
    ID, Family, Script string
    License            FontLicense // OFL / Apache / ISC / vendor-free / system-only / proprietary / unknown
    Commercial, Embeddable, Redistributable, Attribution bool
}
```

- `DefaultStacks`：`latin = Inter + Noto Sans SC + system-ui`，全部 OFL、可嵌入可再分发，
  保证在无 PingFang/雅黑的 Android/Linux/CI 上排版一致。
- 品牌字体：抖音美好体是 OFL（可再分发）；MiSans 免费商用、可嵌入但**禁止再分发字体文件**
  （`Redistributable=false` + `Attribution=true`）。
- `StackCommercial` / `StackReproducible` 给走查用：专有字体 fail，仅系统字体 warn。
- 禁止 `@font-face` 外链（截图取不到），品牌字体只按本地 family 名引用。

#### (3) 图标 `icons.go` + `icon_paths.go`（对齐问题 1、5）

```go
type Icon struct { Name, Group string; Tags []string; Body string; Filled bool }
func IconSprite() string                 // 全部 <symbol>，注入文档 <body> 首部
func IconRef(name string, size int) string
func ExpandIcons(s string) string        // 展开模板里的 {{icon:name:size}}
```

- 74 个图标、24 网格、1.8 描边、`currentColor`（自动继承 Token 色）。
- 分组：`arrow / action / status / nav / media / data`；名字扁平语义（`close` / `check` /
  `chevron-right`），分组放 `Group` 字段，历史字符符号放 `Tags`（`design_icons?query=✕`）。
- 组件模板写 `{{icon:check:12}}`，渲染时展开 —— 保持模板可读、可 diff，且不会被
  字符串拼接淹没。
- 画布 UI 侧的 `static/icons.js` 由 `go generate ./internal/design` 从同一份路径表生成，
  两侧不漂移。
- 走查「图标与符号」扫描 emoji/dingbat 与未解析的图标名，命中即 fail。

约定（沿用 browser-use）：JSON 键 snake_case；错误不抛 JSON-RPC error，
而是 `isError` 结果 + 稳定错误码（`unknown_system` / `unknown_component` /
`capture_timeout` / `canvas_unavailable`）；文本输出首行给人看的摘要，
结构化输出供 Agent 解析。

## 6. 错误与日志

- 错误码常量集中在 `canvas` / `mcp` 包，`canvas.Error{Code, Message, Hint}`。
- 日志：stdlib `log`，前缀 `[adago-design] `；stdio 模式下日志只走 stderr，
  不污染 JSON-RPC 管道。
- panic 兜底：MCP 服务器开 `WithRecovery`（SDK 选项），HTTP handler recover → 500。

## 7. 构建与接入

```powershell
# 构建（GOWORK=off，与其它 mcp_projects 一致）
cd mcp_projects/adago_design
GOWORK=off go build -trimpath -ldflags="-s -w -H windowsgui" -o bin/adago-design.exe .

# ada-go 接入（stdio）
# .adago/mcp.json:
{"id":"adago_design","transport":"stdio",
 "command":"E:\\codes\\go_projects\\ada_go\\mcp_projects\\adago_design\\bin\\adago-design.exe",
 "args":["mcp"],"enabled":true}
```

`scripts/build-mcp.ps1` 增补 `adago-design` 目标（**windowsgui**，无控制台；
stdio JSON-RPC 走继承管道不受影响）。日志写 `<data>/adago-design.log`（4MB 轮换）。
图标三层：`assets/icon.png`（512 母版）→ `go run ./tools/icopack` 生成
`assets/icon.ico` + `internal/native/assets/{icon,tray}.png`；`windres -F pe-x86-64`
把 ico 编成 `rsrc_windows_amd64.syso`（exe 资源）。一键重生成：
`pwsh -File tools/make-icon.ps1`。

## 8. 测试与验收

- `internal/design`：注册表完备性（8 体系、Token 非空、颜色合法 hex）、
  StyleSheet/Compose 生成物包含关键 token 值、组件 HTML 结构快照断言；
  新增规范层不变量：图标命名/路径/精灵覆盖、画板推导值、字体全体系可商用、
  **渲染产物无 emoji 与字符图标**；规格阶梯走查（CSS 字面值须落阶梯——
  新组件的非阶梯 padding 在此被门禁拦下）；节点级走查（`nodeaudit_test.go`）：
  外链 fail、emoji fail、画板契约三态、字族商用判定。
- `internal/canvas`：Store CRUD/持久化/并发、HTTP API 全路径（httptest）、
  截图任务闭环（模拟 UI 回传）/超时路径；P0 加固（`hardening_test.go`）：
  备份轮换与降级恢复、写盘失败进 `PersistError()` 与健康检查、
  `Rev()`/订阅广播、列表剥 HTML 与单节点正文、部分更新指针语义、
  SSE 事件流、`ProbeInstance` 同数据目录判定；CSP 注入（`sanitize_test.go`）：
  注入位置（head/html/片段）、幂等、Add/Update/旧快照装载自愈；
  v4 分文件（`persistfile_test.go`）：round trip、索引零正文、清空删文件、
  孤儿 GC；操作历史（`undo_test.go`）：增改删/连线/清空可逆、栈语义、HTTP 契约；
  **设计文稿**（`print_test.go`）：纸张方向、节点排序与 frame 过滤、封面/概览/索引
  页码、索引分页、HTML 转义、非法主色、文件名与 Content-Disposition、`/print`
  与 `/api/projects/{id}/pdf` 的 200/404/409/501/502 全路径。
- `internal/mcp`：内存 transport 走 `initialize` + `tools/list` +
  `tools/call`（design_tokens、design_preview、canvas_add、canvas_screenshot
  超时路径），断言结果结构；目录类工具与画板透传单测；
  `design_audit` 节点级走查（脏稿 fail 明细 / 净稿满分 / 缺参报错）与
  `design_tokens` brief/全量双形态（`enhance3_test.go`）；
  `OpenCanvas` 注入点（`open_test.go`：原生聚焦优先、每进程至多一次）。
- `internal/config`：界面形态矩阵（`ResolveUI`：serve/mcp × -browser/-window/
  -no-open/-open × `ADAGO_DESIGN_UI`，`config_test.go`）。
- `internal/native`：无 GUI 的纯函数单测（`native_test.go`）：数据目录锁名、
  `window.json` 归一化与 round trip、`/api/health` 解析、端口标签、年龄文案、
  MCP 配置片段。窗口本身靠真机冒烟（见下）。
- `internal/canvas`：`embed_test.go` 锁住页面契约（embed bootstrap 先于样式、
  两条隐藏规则、`js/native.js` dataset 字段、`main.js` 接线）；
  `admin_route_test.go` 锁管理端点路由/状态码/错误码映射（fake Admin/fake Icons）与
  `/api/catalog/palette` 色板预览。
- `internal/design`：`manage_test.go` 覆盖停用持久化与过滤、内置显示信息覆盖
  与恢复默认、内置保护（删除/覆盖均拒绝）、自定义新增/改名/整体 JSON/移除、
  非法主色与非法 Token JSON。
- `internal/design`：`icons_manage_test.go` 覆盖自定义图标全生命周期、内置保护、
  停用持久化与「停用仍可渲染」、分组/别名覆盖与恢复、SVG 校验（脚本/文本/外链/
  事件/style/坏 viewBox）、磁盘加载与设置套用。
- `internal/app`：`systems_test.go` 走 Catalog 管理集成（摘要/停用/新增/编辑/
  JSON/移除/错误码）；`icons_test.go` 走图标 Catalog 集成（新增/详情/停用/
  内置保护/移除/错误码）。
- `internal/mcp`：`systems_test.go` 走 `design_system_manage` 契约
  （list/create/disable→design_systems 隐藏/design_tokens 拒绝/enable/
  内置保护/remove）；`icons_test.go` 走 `design_icon_manage` 契约
  （create→design_icons 可检索/disable 后隐藏/enable/内置保护/非法 SVG/remove）。
- 前端：`go generate` 同步 icons.js；用无头 Chromium 做真实输入事件回归
  （拖动跨越 iframe 区域不丢事件、检查模式 A↔B 跨卡片配对、截图链路出图）。
- 门禁：`GOWORK=off go test ./... && go vet ./...`。
- 冒烟：`serve` 起原生窗口 → 页面可交互 → `/mcp` 调工具新增节点即时出现 →
  截图回传 PNG → Ctrl+R 重载 → F11 全屏 → 二次启动聚焦 → `-browser` 回退。

## 9. 里程碑

- M0：数据模型 + 设计体系 Token/组件/样式生成 + 画布（摆放/预览/截图）+ MCP 工具 + 测试 + 文档。✅
- M1：体系扩到 8 套（+Ant Design/TDesign/Material 3）、design_compare（Token diff + 对比板）、
  design_screen（4 种整页模板）、design_search、canvas_arrange/restore/export。✅
- M2：design_derive（品牌色派生体系，持久化注册）、design_register（自定义体系）、
  design_audit（WCAG 走查）、canvas_connect/canvas_group（连线与分组框，canvas.json v2）。✅
- M3：**原生窗口壳**（mygo + WebView2 内嵌画布，状态条/托盘/单实例/窗口记忆；
  `-browser` 保留旧路径）。✅
- M4（候选）：minimap、框选批量操作、画布内编辑、演示模式、Markdown 设计文档导出、
  ZIP 导出、Web 字体打包、ada-go 插件化、组件级对比。
- M5：**画稿矩阵排版**（`canvas_layout` / `POST /api/layout`：二维矩阵编码、
  同 token 跨格、列宽行高自动推导、`dry_run`、分组框跟随成员重算）。✅
