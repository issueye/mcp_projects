package app

import (
	"fmt"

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
	a.pageHeader(c, tk, "设置", "编辑 config.json;保存后立即按新配置重新扫描。", lucide.Settings())

	busy := a.busy != ""

	area := layout.ScrollArea(c, layout.ScrollAreaProps{Direction: layout.Vertical, Fade: true}, func() {
		ui.Column(c).Padding(12, 16, 24, 16).Gap(16).Children(func() {
			a.pathList(c, "mcpFiles", "要扫描的 mcp.json(绝对路径)。留空时用缺省候选:<home>/.adago/mcp.json 与从工作目录向上找到的 .adago/mcp.json。",
				&a.draft.MCPFiles, "添加 mcp.json")
			a.pathList(c, "skillRoots", "已知的 skill 根目录,启动时递归扫描其中的 SKILL.md。",
				&a.draft.SkillRoots, "添加根目录")
			a.pathList(c, "searchRoots", "按需搜索 SKILL.md 的目录(与 skillRoots 一样参与启动扫描)。",
				&a.draft.SearchRoots, "添加搜索目录")

			layout.Divider(c, layout.DividerProps{})

			a.section(c, "超时与深度", "超时按秒;扫描深度限制 skill 目录递归层数(1 只扫根目录)。")
			ui.Row(c).Gap(16).Children(func() {
				a.numberField(c, "探测超时(秒)", &a.draftProbe)
				a.numberField(c, "调用超时(秒)", &a.draftCall)
				a.numberField(c, "扫描深度", &a.draftDepth)
			})

			if missing := config.MissingMCPFiles(a.draft); len(missing) > 0 {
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
			}

			layout.Divider(c, layout.DividerProps{})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				save := action.Button(c, "保存配置", action.ButtonProps{Variant: action.Primary})
				if busy {
					save.Disabled(true)
				}
				if save.Clicked() {
					a.saveSettings()
				}
				revert := action.Button(c, "放弃修改", action.ButtonProps{})
				if busy {
					revert.Disabled(true)
				}
				if revert.Clicked() {
					a.draftReady = false
					a.ensureDraft()
				}
			})
			display.Text(c, "配置文件:"+config.Path(a.dataDir), display.TextProps{
				FontSize: 10, Code: true, Type: display.TextSecondary,
			})
		})
	})
	area.Grow(1).FillWidth()
}

// pathList 画一组可增删的路径输入。
//
// 增删都推迟到本次构建之后执行:构建期间改切片会让循环里取到的元素指针失效
// (见 mygo-usage 的"边构建边改集合"规则)。
func (a *App) pathList(c *ui.Context, title, desc string, list *[]string, addLabel string) {
	a.section(c, title, desc)

	remove := -1
	ui.Column(c).Gap(6).Children(func() {
		for i := range *list {
			i := i
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				field.Input(c, &(*list)[i], field.InputProps{
					Size: theme.Small, Placeholder: "绝对路径,例如 C:\\Users\\you\\.agents\\skills",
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

		add := action.Button(c, addLabel, action.ButtonProps{Size: theme.Small, Variant: action.Dashed})
		if add.Clicked() {
			*list = append(*list, "")
		}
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
