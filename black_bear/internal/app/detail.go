package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"blackbear/internal/model"
	"blackbear/internal/probe"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// detailPanel 是右侧可拖宽的详情面板。
//
// 它同时承载 MCP 与 SKILL 两种详情:按当前页决定显示哪一种,这样用户切页时
// 面板跟着换内容,不用两套面板。库/设置页不画它(见 body 里的 pageHasDetail)。
func (a *App) detailPanel(c *ui.Context, tk *theme.Tokens) {
	layout.DraggablePanel(c, &a.detailWidth, &a.detailOpen, layout.DraggablePanelProps{
		Placement:         layout.Right,
		MinSize:           320,
		MaxSize:           720,
		CollapseThreshold: 260,
	}, func() {
		ui.Column(c).Fill().Background(tk.BgElevated).
			BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary).Children(func() {
			switch a.activePage {
			case pageMCP:
				a.mcpDetail(c, tk)
			case pageSkill:
				a.skillDetail(c, tk)
			case pageGroups:
				a.groupDetail(c, tk)
			default:
				a.emptyDetail(c, tk)
			}
		})
	})
}

// detailHeader 是详情面板顶部:图标 + 标题 + 标签 + 复制 + 收起。
//
// 面板的收起按钮在这里再做一份,是因为拖拽条上的折叠按钮在窄面板里不显眼;
// 用户想回到"只看列表"时有个明确的出口。
func (a *App) detailHeader(c *ui.Context, tk *theme.Tokens, icon *ui.SVG, title string, tags func(), copyText string) {
	ui.Row(c).MinHeight(48).PaddingX(12).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).FontSize(15).TextColor(tk.Primary)
		ui.Column(c).Grow(1).Gap(3).Children(func() {
			display.Text(c, title, display.TextProps{Strong: true, FontSize: 14, Rows: 1})
			if tags != nil {
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(tags)
			}
		})
		if copyText != "" {
			action.CopyButton(c, copyText, action.CopyButtonProps{Size: theme.Small})
		}
		close := action.ActionIcon(c, lucide.X(), action.ActionIconProps{
			Variant:   action.ActionIconBorderless,
			BlockSize: 26,
			GlyphSize: 13,
			Title:     "收起详情",
		})
		if close.Clicked() {
			a.detailOpen = false
		}
	})
	layout.Divider(c, layout.DividerProps{})
}

// mcpDetail 显示一个 MCP server 的配置详情。
//
// 安全硬要求:env 只显示键名,值一律 ***。这里调 maskEnv 保证那一点。
func (a *App) mcpDetail(c *ui.Context, tk *theme.Tokens) {
	s, ok := a.findMCP(a.selectedMCP)
	if !ok {
		a.emptyDetail(c, tk)
		return
	}

	a.detailHeader(c, tk, transportIcon(s), s.ID, func() {
		display.Tag(c, s.Transport, display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray,
		})
		display.Tag(c, enabledLabel(s), display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: enabledColor(s),
		})
	}, s.ID)

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 12, 16, 12).Gap(12).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				if s.Transport == model.TransportStdio {
					a.fieldCopy(c, tk, "命令", s.Command, s.Command)
					if len(s.Args) > 0 {
						args := strings.Join(s.Args, " ")
						a.fieldCopy(c, tk, "参数", args, args)
					}
				} else {
					a.fieldCopy(c, tk, "URL", s.URL, s.URL)
				}
				if env := maskEnv(s.Env); env != "" {
					a.field(c, tk, "环境变量", env)
					display.Text(c, "值已打码:env 里常有 token,本工具不展示明文。",
						display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
				}
				a.sourceField(c, tk, s)
			})

			layout.Divider(c, layout.DividerProps{Label: "联调"})
			a.probeControls(c, tk, s)
			a.probeResult(c, tk, s)
			a.callResult(c, tk, s)
		})
	})
	area.Grow(1).FillWidth()
}

// skillDetail 显示一个 SKILL 的元信息与 issue 列表。
func (a *App) skillDetail(c *ui.Context, tk *theme.Tokens) {
	s, ok := a.findSkill(a.selectedSk)
	if !ok {
		a.emptyDetail(c, tk)
		return
	}

	name := s.Name
	if name == "" {
		name = s.ID
	}
	a.detailHeader(c, tk, lucide.BookOpen(), name, func() {
		a.issueTag(c, s.Issues)
	}, s.Path)

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 12, 16, 12).Gap(12).Children(func() {
			if s.Description != "" {
				display.Text(c, s.Description, display.TextProps{FontSize: 12, Rows: 4})
			}
			a.fieldCopy(c, tk, "路径", s.Path, s.Path)
			ui.Row(c).Gap(24).AlignItems(ui.Start).Children(func() {
				a.field(c, tk, "大小", fmt.Sprintf("%d 字节", s.Size))
				a.field(c, tk, "修改时间", unixLabel(s.ModifiedUnix))
			})
			if s.Root != "" {
				a.fieldCopy(c, tk, "根目录", s.Root, s.Root)
			}
			if s.ID != "" && s.ID != s.Name {
				a.field(c, tk, "id", s.ID)
			}

			ui.Row(c).Gap(8).Children(func() {
				busy := a.busy != ""
				read := action.Button(c, "查看文件", action.ButtonProps{Size: theme.Small})
				if strings.TrimSpace(s.Path) == "" {
					read.Disabled(true)
				}
				if read.Clicked() {
					a.openSkillView(s)
				}
				imp := action.Button(c, "导入到库", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				if busy || s.Path == "" || s.SourceKind == model.SourceKindLibrary {
					imp.Disabled(true)
				}
				if imp.Clicked() {
					a.importSelectedSkill()
				}
				validate := action.Button(c, "校验", action.ButtonProps{Size: theme.Small})
				if busy || s.Path == "" {
					validate.Disabled(true)
				}
				if validate.Clicked() {
					a.validateSelectedSkill()
				}
			})
			if s.SourceKind == model.SourceKindLibrary {
				display.Text(c, "这条来自自建库,已经在库里,无需再导入。",
					display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
			}
			if a.busy != "" {
				a.busyLine(c, tk)
			}

			layout.Divider(c, layout.DividerProps{Label: "校验结果"})
			if len(s.Issues) == 0 {
				feedback.Alert(c, "没有发现问题", feedback.AlertProps{
					Type: feedback.Success,
				})
				return
			}
			for _, it := range s.Issues {
				typ := feedback.Info
				switch it.Level {
				case model.LevelError:
					typ = feedback.Error
				case model.LevelWarn:
					typ = feedback.Warning
				}
				desc := it.Message
				if it.Hint != "" {
					desc += "\n提示: " + it.Hint
				}
				feedback.Alert(c, it.Code, feedback.AlertProps{
					Description: desc,
					Type:        typ,
				})
			}
		})
	})
	area.Grow(1).FillWidth()
}

// sourceField 是"来源"一行:文件/库标签 + 路径 + 复制。
func (a *App) sourceField(c *ui.Context, tk *theme.Tokens, s model.MCPServer) {
	kind := firstNonEmpty(s.SourceKind, model.SourceKindFile)
	ui.Column(c).Gap(2).Children(func() {
		display.Text(c, "来源", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
			display.Tag(c, map[string]string{
				model.SourceKindFile:    "文件",
				model.SourceKindLibrary: "库",
			}[kind], display.TagProps{
				Size: theme.Small, Variant: display.TagOutlined, Color: display.TagGray,
			})
			display.Text(c, clip(s.SourceFile, 120), display.TextProps{
				FontSize: 11, Code: true, Rows: 3,
			}).Grow(1)
			if s.SourceFile != "" {
				action.CopyButton(c, s.SourceFile, action.CopyButtonProps{Size: theme.Small})
			}
		})
	})
}

// field 是一行"标签 + 值"。
//
// 值用 Code 字体:路径、命令、env 这类内容用等宽更易读,也避免中文换行错位。
func (a *App) field(c *ui.Context, tk *theme.Tokens, label, value string) {
	a.fieldCopy(c, tk, label, value, "")
}

// fieldCopy 与 field 相同,但当 copyText 非空时在右侧给一个复制按钮。
func (a *App) fieldCopy(c *ui.Context, tk *theme.Tokens, label, value, copyText string) {
	if value == "" {
		value = "—"
	}
	ui.Column(c).Gap(2).Children(func() {
		display.Text(c, label, display.TextProps{FontSize: 11, Type: display.TextSecondary})
		ui.Row(c).Gap(6).AlignItems(ui.Start).Children(func() {
			display.Text(c, value, display.TextProps{FontSize: 12, Code: true, Rows: 4}).Grow(1)
			if copyText != "" {
				action.CopyButton(c, copyText, action.CopyButtonProps{Size: theme.Small})
			}
		})
	})
}

// busyLine 是"进行中"一行:小转轮 + 当前操作名。
func (a *App) busyLine(c *ui.Context, tk *theme.Tokens) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
		display.Text(c, a.busy+"…", display.TextProps{FontSize: 10, Type: display.TextSecondary})
	})
}

// emptyDetail 是没有选中项时的空状态。只在 MCP/SKILL 页出现。
func (a *App) emptyDetail(c *ui.Context, tk *theme.Tokens) {
	ui.Column(c).Fill().Center().Children(func() {
		display.Empty(c, display.EmptyProps{
			Icon:        lucide.MousePointerClick(),
			Title:       "从左侧选一项查看详情",
			Description: "MCP 页显示 server 配置;SKILL 页显示描述与校验结果。",
		})
	})
}

// ---- 联调:探测 / 调用 ------------------------------------------------------

// probeControls 是 MCP 详情里的三个动作:探测、调用、导入到库。
// 探测与调用都会真的起子进程或建连接,所以运行期间按钮禁用,避免重复触发。
func (a *App) probeControls(c *ui.Context, tk *theme.Tokens, s model.MCPServer) {
	busy := a.busy != ""
	hasTools := len(a.callTools()) > 0

	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			probe := action.Button(c, "连接并列出工具", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
			if busy {
				probe.Disabled(true)
			}
			if probe.Clicked() {
				a.probeSelected()
			}

			call := action.Button(c, "调用工具", action.ButtonProps{Size: theme.Small})
			if busy || !hasTools {
				call.Disabled(true)
			}
			if call.Clicked() {
				a.openCall()
			}

			imp := action.Button(c, "导入到库", action.ButtonProps{Size: theme.Small})
			if busy || s.SourceKind != model.SourceKindFile || s.SourceFile == "" {
				imp.Disabled(true)
			}
			if imp.Clicked() {
				a.importSelectedMCP()
			}
		})

		if busy {
			a.busyLine(c, tk)
		}

		// 禁用态没有 Tooltip(悬停与读屏都拿不到),原因只能写在可见文字里。
		switch {
		case !hasTools && !busy:
			display.Text(c, "「调用工具」要先探测一次 —— 它需要知道这个 MCP 有哪些工具。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
		case s.SourceKind != model.SourceKindFile:
			display.Text(c, "这条来自自建库,已经在库里,无需再导入。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
		}
	})
}

// probeResult 展示最近一次探测的结果(只显示属于当前选中项的)。
func (a *App) probeResult(c *ui.Context, tk *theme.Tokens, s model.MCPServer) {
	if a.probeID != s.ID {
		return
	}
	if a.probeErr != "" {
		feedback.Alert(c, "探测失败", feedback.AlertProps{Type: feedback.Error, Description: a.probeErr})
		return
	}
	res := a.probeRes
	if !res.OK {
		return
	}

	display.Text(c, fmt.Sprintf("已连接 %s %s · 协议 %s · %d 个工具 · %dms",
		firstNonEmpty(res.ServerInfo.Name, "?"), firstNonEmpty(res.ServerInfo.Version, "?"),
		firstNonEmpty(res.ProtocolVersion, "?"), len(res.Tools), res.MS),
		display.TextProps{FontSize: 11, Type: display.TextSecondary, Rows: 3})

	if res.StderrTail != "" {
		feedback.Alert(c, "stderr 尾部", feedback.AlertProps{
			Type: feedback.Warning, Description: res.StderrTail,
		})
	}

	for _, t := range res.Tools {
		t := t
		block := layout.Block(c, layout.BlockProps{Variant: layout.BlockFilled}).Padding(8)
		block.Children(func() {
			ui.Column(c).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					display.Text(c, t.Name, display.TextProps{Code: true, Strong: true, FontSize: 11}).Grow(1)
					action.CopyButton(c, t.Name, action.CopyButtonProps{Size: theme.Small})
				})
				if t.Description != "" {
					display.Text(c, t.Description, display.TextProps{
						FontSize: 11, Type: display.TextSecondary, Rows: 2,
					})
				}
				if raw := schemaText(t.InputSchema); raw != "" {
					open := a.schemaToggle(s.ID + "\x00" + t.Name)
					ui.Collapsible(c, t.Name+" · inputSchema", open, func() {
						a.codeBlock(c, tk, raw, 0)
					})
				}
			})
		})
	}
}

// callResult 展示最近一次工具调用的结果(只显示属于当前选中项的)。
func (a *App) callResult(c *ui.Context, tk *theme.Tokens, s model.MCPServer) {
	if a.callServer != s.ID {
		return
	}
	if a.callErr != "" {
		feedback.Alert(c, "调用失败", feedback.AlertProps{Type: feedback.Error, Description: a.callErr})
		return
	}
	if a.callText == "" && !a.callIsError {
		return
	}

	layout.Divider(c, layout.DividerProps{Label: "调用结果"})
	if a.callIsError {
		feedback.Alert(c, "工具返回 isError", feedback.AlertProps{
			Type:        feedback.Warning,
			Description: "结果仍附在下面;按错误文本修正参数后重试。",
		})
	}
	a.codeBlock(c, tk, a.callText, 0)
}

// codeBlock 是只读的等宽文本块。
//
// 刻意不用 lobe 的 code 包:它 import rsc.io/qr(二维码工具),会把一个本模块
// 用不到的第三方模块拉进 go.sum,而 SPEC 第 2 节把依赖白名单钉死了。
// 这里用 layout.Block + 等宽 display.Text 达到同样的可读性,不新增依赖。
func (a *App) codeBlock(c *ui.Context, tk *theme.Tokens, text string, rows int) {
	if strings.TrimSpace(text) == "" {
		return
	}
	block := layout.Block(c, layout.BlockProps{Variant: layout.BlockFilled}).Padding(8).FillWidth()
	block.Children(func() {
		display.Text(c, text, display.TextProps{FontSize: 11, Code: true, Rows: rows})
	})
}

// schemaText 把 inputSchema 缩进成可读 JSON;空 schema 返回 ""。
func schemaText(schema map[string]any) string {
	if len(schema) == 0 {
		return ""
	}
	raw, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return ""
	}
	return string(raw)
}

// schemaToggle 返回某工具 inputSchema 折叠块的开关状态。
// 状态挂在 App 上而不是每帧重建:折叠后要能一直记住。
func (a *App) schemaToggle(key string) *bool {
	if a.schemaOpen == nil {
		a.schemaOpen = map[string]*bool{}
	}
	v, ok := a.schemaOpen[key]
	if !ok {
		v = new(bool)
		a.schemaOpen[key] = v
	}
	return v
}

// callDialog 画调用弹窗与二次确认。确认框是硬要求:调用会真的执行副作用。
func (a *App) callDialog(c *ui.Context) {
	if a.callOpen {
		ok := feedback.Modal(c, &a.callOpen, feedback.ModalProps{
			Title:      "调用工具 · " + a.callServer,
			Width:      560,
			OkText:     "调用",
			CancelText: "取消",
		}, func() {
			a.callForm(c)
		})
		if ok {
			// 参数不合法时保持弹窗打开,错误提示才看得见。
			if a.submitCall() {
				a.callOpen = false
			}
		}
	}

	if a.confirmCall {
		switch ui.AlertDialog(c, &a.confirmCall,
			"确认执行 "+a.callServer+"."+a.callTool+"?",
			"这会真的执行该工具的副作用(可能写文件、发起网络请求或操作浏览器),无法撤销。",
			"取消", "确认调用") {
		case 1:
			a.runCall()
		}
	}
}

// callForm 是调用弹窗的内容:选工具、看它的说明与 schema、填 JSON 参数。
func (a *App) callForm(c *ui.Context) {
	ui.Column(c).Gap(10).Children(func() {
		display.Text(c, "MCP: "+a.callServer, display.TextProps{FontSize: 11, Type: display.TextSecondary})
		display.Text(c, "工具", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		tools := a.callTools()
		if len(tools) > 0 {
			opts := make([]field.SelectOption, 0, len(tools))
			for _, t := range tools {
				opts = append(opts, field.SelectOption{Value: t.Name, Label: t.Name})
			}
			field.Select(c, &a.callTool, field.SelectProps{
				Options: opts, Placeholder: "选择工具", Size: theme.Small,
			})
			if info, ok := findTool(tools, a.callTool); ok {
				if info.Description != "" {
					display.Text(c, info.Description, display.TextProps{
						FontSize: 11, Type: display.TextSecondary, Rows: 2,
					})
				}
				if raw := schemaText(info.InputSchema); raw != "" {
					ui.Collapsible(c, "参数 schema", a.schemaToggle("call:"+a.callTool), func() {
						a.codeBlock(c, theme.TokensOf(c), raw, 0)
					})
				}
			}
		} else {
			field.Input(c, &a.callTool, field.InputProps{
				Size: theme.Small, Placeholder: "工具名(先探测一次可得到列表)",
			})
		}

		display.Text(c, "参数(JSON 对象,留空表示无参)", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		field.TextArea(c, &a.callArgs, field.TextAreaProps{
			MinRows: 6, MaxRows: 14, Placeholder: "{\n  \"path\": \"C:\\\\data\\\\x.json\"\n}",
		})

		if a.callFormErr != "" {
			feedback.Alert(c, "参数有误", feedback.AlertProps{
				Type: feedback.Error, Description: a.callFormErr,
			})
		}
		display.Text(c, "点「调用」后会再弹一次确认 —— 该操作有真实副作用。",
			display.TextProps{FontSize: 10, Type: display.TextWarning, Rows: 2})
	})
}

// findTool 按名字在当前探测结果里找工具。
func findTool(tools []probe.ToolInfo, name string) (probe.ToolInfo, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return probe.ToolInfo{}, false
}

// unixLabel 把 Unix 秒转成本地时间文本;0 表示未知,返回空串(UI 会显示 —)。
func unixLabel(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04:05")
}

// enabledColor 给"启用状态"标签挑颜色:启用绿、停用灰、未指定也灰。
func enabledColor(s model.MCPServer) display.TagColor {
	if s.Enabled != nil && *s.Enabled {
		return display.TagSuccess
	}
	return display.TagGray
}

// ---- 状态条 ----------------------------------------------------------------

// statusBar 是一条"墨条":浅色主题下黑底白字,深色主题下翻成白底黑字。
// 这是整套黑白设计里唯一的一块反白区域,把窗口和信息层级封口;
// 所有颜色仍取自 Token(tk.Text / tk.BgContainer),不写死色值。
func (a *App) statusBar(c *ui.Context, tk *theme.Tokens) {
	busy := a.busy
	if busy == "" && a.scanning {
		busy = "扫描中"
	}
	paper := tk.BgContainer
	item := func(icon *ui.SVG, label string) {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).FontSize(11).TextColor(paper.Alpha(0.8))
			ui.Text(c, label).FontSize(10).TextColor(paper)
		})
	}
	rule := func() { ui.Box(c).Width(1).Height(12).Background(paper.Alpha(0.28)) }

	ui.Row(c).Height(statusBarH).PaddingX(10).Gap(8).AlignItems(ui.Center).
		Background(tk.Text).Children(func() {
		item(lucide.Plug(), fmt.Sprintf("%d MCP", len(a.servers)))
		rule()
		item(lucide.BookOpen(), fmt.Sprintf("%d SKILL", len(a.skills)))
		rule()
		item(lucide.Library(), fmt.Sprintf("库 %d 项", a.libStats.MCPServers+a.libStats.Skills))
		rule()
		item(lucide.Grid2X2(), "配置组 "+fmt.Sprintf("%d", len(a.groups))+groupRunningLabel(a.gwStatus))
		if a.lastOpMS > 0 {
			rule()
			ui.Text(c, fmt.Sprintf("上次操作 %dms", a.lastOpMS)).FontSize(10).TextColor(paper.Alpha(0.85))
		}
		if busy != "" {
			rule()
			ui.Text(c, busy+"…").FontSize(10).TextColor(paper)
		}
		ui.Row(c).Grow(1)
		if a.lastErr != "" {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, lucide.CircleAlert()).FontSize(11).TextColor(paper)
				ui.Text(c, clip(a.lastErr, 80)).FontSize(10).TextColor(paper)
			})
		} else {
			ui.Text(c, clipPath(a.dataDir, 64)).FontSize(10).TextColor(paper.Alpha(0.75))
		}
	})
}

// clipPath 保留路径的头尾,中间用 … 省略:比单纯截断尾部更能认出目录。
func clipPath(p string, n int) string {
	r := []rune(p)
	if len(r) <= n || n < 8 {
		return p
	}
	head := n * 2 / 5
	tail := n - head - 1
	return string(r[:head]) + "…" + string(r[len(r)-tail:])
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
