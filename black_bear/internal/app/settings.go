package app

import (
	"fmt"
	"math"
	"reflect"

	"blackbear/internal/config"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/action"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/layout"
	"github.com/lobehub/lobe-mygo/pkg/lucide"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// numberFieldWidth 给三个数值输入一个固定宽度:数字要一眼可比,宽度由内容定,
// 不跟随窗口拉伸(它们是短值,拉宽只会让人以为要填长文本)。
const numberFieldWidth float32 = 160

// settingsPage 是 config.json 的编辑页。
//
// 编辑的是 a.draft(副本):点保存才落盘,点放弃就重新拷贝。保存成功后
// a.cfg 换成新值并重新扫描,页面上的数字/路径立刻生效。
func (a *App) settingsPage(c *ui.Context, tk *theme.Tokens) {
	a.ensureDraft()
	dirty := a.draftDirty()

	a.pageHeader(c, tk, "设置", "编辑 config.json;保存后立即按新配置重新扫描。", lucide.Settings(), func() {
		if dirty {
			display.Tag(c, "未保存", display.TagProps{
				Size: theme.Small, Variant: display.TagOutlined, Color: display.TagWarning,
			})
		}
		save := action.Button(c, "保存配置", action.ButtonProps{Variant: action.Primary, Size: theme.Small})
		if a.busy != "" {
			save.Disabled(true)
		}
		if save.Clicked() {
			a.saveSettings()
		}
		revert := action.Button(c, "放弃修改", action.ButtonProps{Size: theme.Small})
		if a.busy != "" || !dirty {
			revert.Disabled(true)
		}
		if revert.Clicked() {
			a.draftReady = false
			a.ensureDraft()
			a.succeed("已放弃未保存的修改")
		}
	})

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(16, 16, 24, 16).Gap(14).Children(func() {
			a.card(c, tk, lucide.FileJson(), "mcpFiles",
				"要扫描的 mcp.json(绝对路径)。留空时用缺省候选:<home>/.adago/mcp.json 与从工作目录向上找到的 .adago/mcp.json。",
				func() {
					a.pathListBody(c, &a.draft.MCPFiles, "添加 mcp.json",
						`C:\Users\you\.adago\mcp.json`)
				})
			a.card(c, tk, lucide.BookOpen(), "skillRoots",
				"已知的 skill 根目录,启动时递归扫描其中的 SKILL.md。", func() {
					a.pathListBody(c, &a.draft.SkillRoots, "添加根目录",
						`C:\Users\you\.agents\skills`)
				})
			a.card(c, tk, lucide.FolderSearch(), "searchRoots",
				"按需搜索 SKILL.md 的目录(与 skillRoots 一样参与启动扫描)。", func() {
					a.pathListBody(c, &a.draft.SearchRoots, "添加搜索目录",
						`D:\projects`)
				})

			a.scanProblemsCard(c, tk)

			a.card(c, tk, lucide.SlidersHorizontal(), "超时与深度",
				"超时按秒;扫描深度限制 skill 目录递归层数(1 只扫根目录)。", func() {
					ui.Row(c).Gap(16).Children(func() {
						a.numberField(c, "探测超时(秒)", &a.draftProbe)
						a.numberField(c, "调用超时(秒)", &a.draftCall)
						a.numberField(c, "扫描深度", &a.draftDepth)
						a.numberField(c, "网关端口", &a.draftPort)
					})
					if missing := config.MissingMCPFiles(a.draft); len(missing) > 0 {
						ui.Column(c).Margin(12, 0, 0, 0).Children(func() {
							desc := ""
							for i, p := range missing {
								if i >= 3 {
									desc += fmt.Sprintf("\n…另有 %d 个", len(missing)-3)
									break
								}
								desc += "\n- " + p
							}
							feedback.Alert(c, fmt.Sprintf("%d 个 mcp 文件当前不存在", len(missing)),
								feedback.AlertProps{Type: feedback.Warning, Description: desc})
						})
					}
				})

			layout.Divider(c, layout.DividerProps{})

			display.Text(c, "配置文件:"+config.Path(a.dataDir), display.TextProps{
				FontSize: 10, Code: true, Type: display.TextSecondary,
			})
			display.Text(c, "保存会立即按新配置重新扫描;未保存的改动只存在于这个窗口。", display.TextProps{
				FontSize: 10, Type: display.TextSecondary,
			})
		})
	})
	area.Grow(1).FillWidth()
}

// scanProblemsCard 逐条列出上次扫描没能用上的配置(坏 JSON、被跳过的条目、
// 不是目录……)。只在有问题时出现:这些路径不修,MCP / SKILL 列表就一直缺条目,
// 而光看列表看不出原因。
func (a *App) scanProblemsCard(c *ui.Context, tk *theme.Tokens) {
	problems := activeScanProblems(a.scanProblems)
	if len(problems) == 0 {
		return
	}
	a.card(c, tk, lucide.CircleAlert(), fmt.Sprintf("扫描问题 · %d 处", len(problems)),
		"上次扫描时这些配置没能用上,列表因此缺少条目。修好后点标题栏的刷新。", func() {
			for _, p := range problems {
				feedback.Alert(c, p.Path, feedback.AlertProps{
					Type:        feedback.Error,
					Description: problemDetail(p),
				})
			}
		})
}

// pathListBody 画一组可增删的路径输入(卡片正文)。
//
// 增删都推迟到本次构建之后执行:构建期间改切片会让循环里取到的元素指针失效
// (见 mygo-usage 的"边构建边改集合"规则)。
func (a *App) pathListBody(c *ui.Context, list *[]string, addLabel, placeholder string) {
	remove := -1
	ui.Column(c).Gap(6).Children(func() {
		if len(*list) == 0 {
			display.Text(c, "还没有配置项。", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		}
		for i := range *list {
			i := i
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				field.Input(c, &(*list)[i], field.InputProps{
					Size: theme.Small, Placeholder: placeholder,
				}).Grow(1)
				del := action.ActionIcon(c, lucide.Trash2(), action.ActionIconProps{
					Variant:   action.ActionIconBorderless,
					BlockSize: 24,
					GlyphSize: 12,
					Title:     "删除这一项",
					Danger:    true,
				})
				if del.Clicked() {
					remove = i
				}
			})
		}

		ui.Row(c).Children(func() {
			add := action.Button(c, addLabel, action.ButtonProps{Size: theme.Small, Variant: action.Dashed})
			if add.Clicked() {
				*list = append(*list, "")
			}
		})
	})

	if remove >= 0 && remove < len(*list) {
		*list = append((*list)[:remove], (*list)[remove+1:]...)
	}
}

// numberField 是一个"标签 + 数字输入"的窄列。
func (a *App) numberField(c *ui.Context, label string, v *float64) {
	ui.Column(c).Gap(4).Width(numberFieldWidth).Children(func() {
		display.Text(c, label, display.TextProps{FontSize: 10, Type: display.TextSecondary})
		field.InputNumber(c, v, field.InputNumberProps{Size: theme.Small, Step: 1, Precision: 0})
	})
}

// draftDirty 报告草稿是否与生效配置不同。
//
// 数字输入绑在 float64 字段上,要先取整再和 a.cfg 比;路径比较前也做同样的
// 归一化,否则 "C:\x" 与 "c:\x" 会被误判为有改动。保存按钮据此禁用。
func (a *App) draftDirty() bool {
	d := cloneConfig(a.draft)
	d.ProbeTimeoutSec = int(math.Round(a.draftProbe))
	d.CallTimeoutSec = int(math.Round(a.draftCall))
	d.MaxScanDepth = int(math.Round(a.draftDepth))
	d.GatewayPort = int(math.Round(a.draftPort))
	d.Normalize()
	return !reflect.DeepEqual(d, a.cfg)
}
