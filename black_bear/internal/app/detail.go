package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"blackbear/internal/model"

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
// 面板跟着换内容,不用两套面板。
func (a *App) detailPanel(c *ui.Context, tk *theme.Tokens) {
	layout.DraggablePanel(c, &a.detailWidth, &a.detailOpen, layout.DraggablePanelProps{
		Placement: layout.Right,
		MinSize:   320,
		MaxSize:   720,
	}, func() {
		ui.Column(c).Fill().Background(tk.BgElevated).
			BorderWidth(0, 0, 0, 1).BorderColor(tk.BorderSecondary).Children(func() {
			switch a.activePage {
			case pageMCP:
				a.mcpDetail(c, tk)
			case pageSkill:
				a.skillDetail(c, tk)
			default:
				a.emptyDetail(c, tk)
			}
		})
	})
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

	ui.Row(c).Height(44).PaddingX(12).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, transportIcon(s)).FontSize(14).TextColor(tk.Primary)
		display.Text(c, s.ID, display.TextProps{Strong: true, FontSize: 13, Rows: 1}).Grow(1)
		display.Tag(c, s.Transport, display.TagProps{
			Size: theme.Small, Variant: display.TagOutlined, Color: display.TagInfo,
		})
	})
	layout.Divider(c, layout.DividerProps{})

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
			a.field(c, tk, "传输", s.Transport)
			if s.Transport == model.TransportStdio {
				a.field(c, tk, "命令", s.Command)
				if len(s.Args) > 0 {
					a.field(c, tk, "参数", fmt.Sprintf("%v", s.Args))
				}
			} else {
				a.field(c, tk, "URL", s.URL)
			}
			if env := maskEnv(s.Env); env != "" {
				a.field(c, tk, "环境变量", env)
				display.Text(c, "值已打码:env 里常有 token,本工具不展示明文。",
					display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
			}
			a.field(c, tk, "启用状态", enabledLabel(s))
			a.field(c, tk, "来源",
				firstNonEmpty(s.SourceKind, model.SourceKindFile)+" · "+clip(s.SourceFile, 40))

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

	ui.Row(c).Height(44).PaddingX(12).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.BookOpen()).FontSize(14).TextColor(tk.Primary)
		name := s.Name
		if name == "" {
			name = s.ID
		}
		display.Text(c, name, display.TextProps{Strong: true, FontSize: 13, Rows: 1}).Grow(1)
		if errs, warns := issueCount(s.Issues); errs > 0 {
			display.Tag(c, fmt.Sprintf("%d error", errs), display.TagProps{
				Size: theme.Small, Variant: display.TagOutlined, Color: display.TagError,
			})
		} else if warns > 0 {
			display.Tag(c, fmt.Sprintf("%d warn", warns), display.TagProps{
				Size: theme.Small, Variant: display.TagOutlined, Color: display.TagWarning,
			})
		} else {
			display.Tag(c, "通过", display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Color: display.TagSuccess,
			})
		}
	})
	layout.Divider(c, layout.DividerProps{})

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 12, 16, 12).Gap(10).Children(func() {
			a.field(c, tk, "id", s.ID)
			a.field(c, tk, "description", s.Description)
			a.field(c, tk, "路径", s.Path)
			a.field(c, tk, "大小", fmt.Sprintf("%d 字节", s.Size))
			a.field(c, tk, "修改时间", unixLabel(s.ModifiedUnix))

			ui.Row(c).Gap(8).Children(func() {
				busy := a.busy != ""
				imp := action.Button(c, "导入到库", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
				if busy || s.Path == "" {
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
			if a.busy != "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
					display.Text(c, a.busy+"…", display.TextProps{FontSize: 10, Type: display.TextSecondary})
				})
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

// field 是一行"标签 + 值"。
//
// 值用 Code 字体:路径、命令、env 这类内容用等宽更易读,也避免中文换行错位。
func (a *App) field(c *ui.Context, tk *theme.Tokens, label, value string) {
	if value == "" {
		value = "—"
	}
	ui.Column(c).Gap(2).Children(func() {
		display.Text(c, label, display.TextProps{FontSize: 10, Type: display.TextSecondary})
		display.Text(c, value, display.TextProps{FontSize: 11, Code: true, Rows: 4})
	})
}

// emptyDetail 是没有选中项时的空状态。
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
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
				display.Text(c, a.busy+"…", display.TextProps{FontSize: 10, Type: display.TextSecondary})
			})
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
		display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 3})

	if res.StderrTail != "" {
		feedback.Alert(c, "stderr 尾部", feedback.AlertProps{
			Type: feedback.Warning, Description: res.StderrTail,
		})
	}

	for _, t := range res.Tools {
		t := t
		ui.Column(c).Gap(3).Children(func() {
			display.Text(c, t.Name, display.TextProps{Code: true, Strong: true, FontSize: 11})
			if t.Description != "" {
				display.Text(c, t.Description, display.TextProps{
					FontSize: 10, Type: display.TextSecondary, Rows: 2,
				})
			}
			if len(t.InputSchema) > 0 {
				if raw, err := json.MarshalIndent(t.InputSchema, "", "  "); err == nil {
					open := a.schemaToggle(s.ID + "\x00" + t.Name)
					ui.Collapsible(c, t.Name+" · inputSchema", open, func() {
						a.codeBlock(c, tk, string(raw), 0)
					})
				}
			}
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
	block := layout.Block(c, layout.BlockProps{Variant: layout.BlockFilled}).Padding(8)
	block.Children(func() {
		display.Text(c, text, display.TextProps{FontSize: 10, Code: true, Rows: rows})
	})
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

// callForm 是调用弹窗的内容:选工具、填 JSON 参数、看参数错误。
func (a *App) callForm(c *ui.Context) {
	ui.Column(c).Gap(10).Children(func() {
		display.Text(c, "MCP: "+a.callServer, display.TextProps{FontSize: 11, Type: display.TextSecondary})
		display.Text(c, "工具", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		if tools := a.callTools(); len(tools) > 0 {
			opts := make([]field.SelectOption, 0, len(tools))
			for _, t := range tools {
				opts = append(opts, field.SelectOption{Value: t.Name, Label: t.Name})
			}
			field.Select(c, &a.callTool, field.SelectProps{
				Options: opts, Placeholder: "选择工具", Size: theme.Small,
			})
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

// unixLabel 把 Unix 秒转成本地时间文本;0 表示未知,返回空串(UI 会显示 —)。
func unixLabel(sec int64) string {
	if sec <= 0 {
		return ""
	}
	return time.Unix(sec, 0).Format("2006-01-02 15:04:05")
}

// ---- 状态条 ----------------------------------------------------------------

func (a *App) statusBar(c *ui.Context, tk *theme.Tokens) {
	busy := a.busy
	if busy == "" && a.scanning {
		busy = "扫描中"
	}
	ui.Row(c).Height(statusBarH).PaddingX(8).Gap(6).AlignItems(ui.Center).
		Background(tk.BgContainer).BorderWidth(1, 0, 0, 0).BorderColor(tk.BorderSecondary).
		Children(func() {
			display.Tag(c, fmt.Sprintf("%d MCP", len(a.servers)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Icon: lucide.Plug(),
			})
			layout.Divider(c, layout.DividerProps{Vertical: true})
			display.Tag(c, fmt.Sprintf("%d SKILL", len(a.skills)), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Icon: lucide.BookOpen(),
			})
			layout.Divider(c, layout.DividerProps{Vertical: true})
			display.Tag(c, fmt.Sprintf("库 %d/%d", a.libStats.MCPServers, a.libStats.Skills), display.TagProps{
				Size: theme.Small, Variant: display.TagBorderless, Icon: lucide.Library(),
			})
			if a.lastOpMS > 0 {
				layout.Divider(c, layout.DividerProps{Vertical: true})
				display.Text(c, fmt.Sprintf("上次操作 %dms", a.lastOpMS),
					display.TextProps{FontSize: 10, Type: display.TextSecondary})
			}
			if busy != "" {
				layout.Divider(c, layout.DividerProps{Vertical: true})
				feedback.Spin(c, feedback.SpinProps{Size: theme.Small, CustomSize: 12}, nil)
				display.Text(c, busy+"…", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			}
			ui.Row(c).Grow(1)
			if a.lastErr != "" {
				display.Text(c, clip(a.lastErr, 90), display.TextProps{
					FontSize: 10, Type: display.TextDanger, Rows: 1,
				})
			} else {
				display.Text(c, clip(a.dataDir, 70), display.TextProps{
					FontSize: 10, Code: true, Type: display.TextSecondary, Rows: 1,
				})
			}
		})
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
