package app

// 本文件是右键菜单牵出来的几个弹窗：编辑 MCP、编辑 SKILL.md、填路径的
// 导入/导出、以及移除前的二次确认。它们都只改 App 字段或调已有的动作函数，
// 真正的读写在 goroutine 里做完后经 mygo.RunOnMain 回到主循环。

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"blackbear/internal/model"
	"blackbear/internal/skillmd"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// 路径弹窗的种类。
const (
	promptImportMCP   = "import-mcp"
	promptImportSkill = "import-skill"
	promptExportMCP   = "export-mcp"
	promptExportSkill = "export-skill"
	promptExportGroup = "export-group"
)

// ---- 路径弹窗 --------------------------------------------------------------

// openPrompt 打开"填一个路径"的弹窗；kind 决定标题与提交后的动作。
func (a *App) openPrompt(kind, id, value string) {
	a.promptOpen = true
	a.promptKind = kind
	a.promptID = id
	a.promptValue = value
	a.promptErr = ""
}

type promptSpec struct {
	title, label, placeholder, hint, ok string
}

func (a *App) promptSpec() promptSpec {
	switch a.promptKind {
	case promptImportMCP:
		return promptSpec{
			title:       "导入 mcp.json",
			label:       "mcp.json 绝对路径",
			placeholder: firstNonEmpty(firstNonEmpty(a.cfg.MCPFiles...), `C:\Users\you\.adago\mcp.json`),
			hint:        "按 id 合并进库：库里没有则新增，已有则覆盖（旧库先备份）。",
			ok:          "导入",
		}
	case promptImportSkill:
		return promptSpec{
			title:       "导入 skill 目录",
			label:       "skill 目录绝对路径",
			placeholder: firstNonEmpty(firstNonEmpty(a.cfg.SkillRoots...), `C:\Users\you\.agents\skills`),
			hint:        "递归查找 SKILL.md，正文复制到 <data>/skills/<id>/SKILL.md。",
			ok:          "导入",
		}
	case promptExportMCP:
		return promptSpec{
			title:       "导出 mcp.json",
			label:       "目标 mcp.json 绝对路径",
			placeholder: `C:\Users\you\.adago\mcp.json`,
			hint:        "把整个自建库导出成一份 mcp.json；目标已存在时先备份。",
			ok:          "导出",
		}
	case promptExportSkill:
		return promptSpec{
			title:       "导出 SKILL · " + a.promptID,
			label:       "目标父目录",
			placeholder: `C:\Users\you\.agents\skills`,
			hint:        "写到 <父目录>/" + a.promptID + "/SKILL.md；目标已存在时先备份。",
			ok:          "导出",
		}
	case promptExportGroup:
		return promptSpec{
			title:       "导出配置组 · " + a.promptID,
			label:       "目标 mcp.json 绝对路径",
			placeholder: filepathSlash(a.dataDir) + "/group-export.mcp.json",
			hint:        "只导出该组的成员（成员必须是库里的 id）；目标已存在时先备份。",
			ok:          "导出",
		}
	}
	return promptSpec{title: "路径", label: "绝对路径", ok: "确定"}
}

// promptDialog 画路径弹窗。提交只在路径非空时进行，错误留在弹窗里。
func (a *App) promptDialog(c *ui.Context) {
	if !a.promptOpen {
		return
	}
	spec := a.promptSpec()
	ok := feedback.Modal(c, &a.promptOpen, feedback.ModalProps{
		Title:      spec.title,
		Width:      600,
		OkText:     spec.ok,
		CancelText: "取消",
	}, func() {
		ui.Column(c).Gap(8).Children(func() {
			display.Text(c, spec.label, display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.Input(c, &a.promptValue, field.InputProps{
				Size: theme.Small, Placeholder: spec.placeholder,
			}).Grow(1)
			if spec.hint != "" {
				display.Text(c, spec.hint, display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 3})
			}
			if a.promptErr != "" {
				feedback.Alert(c, "路径有误", feedback.AlertProps{Type: feedback.Error, Description: a.promptErr})
			}
		})
	})
	if ok {
		if err := a.submitPrompt(); err != nil {
			a.promptErr = err.Error()
			a.promptOpen = true
		}
	}
}

// submitPrompt 把路径交给已有的导入/导出函数。
func (a *App) submitPrompt() error {
	path := strings.TrimSpace(a.promptValue)
	if path == "" {
		return fmt.Errorf("路径不能为空")
	}
	switch a.promptKind {
	case promptImportMCP:
		a.libMCPPath = path
		a.importMCPFile(path)
	case promptImportSkill:
		a.libSkillDir = path
		a.importSkillDir(path)
	case promptExportMCP:
		a.libExportPath = path
		a.exportMCPFile(path)
	case promptExportSkill:
		a.libExportRoot = path
		a.exportSkill(a.promptID, path)
	case promptExportGroup:
		a.exportPath = path
		a.exportGroup(a.promptID)
	default:
		return fmt.Errorf("未知的操作 %q", a.promptKind)
	}
	return nil
}

// ---- 编辑 MCP --------------------------------------------------------------

// openEditMCP 用当前条目预填"添加 MCP"的同一套字段，并记住来源，保存时写回原处。
func (a *App) openEditMCP(s model.MCPServer) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	a.editOpen = true
	a.editOriginal = s
	a.addID = s.ID
	a.addTransIdx = transportIndex(s.Transport)
	a.addCommand = s.Command
	a.addArgs = strings.Join(s.Args, "\n")
	a.addURL = s.URL
	a.addEnv = envLines(s.Env)
	a.addEnabled = s.Enabled == nil || *s.Enabled
	a.addProbe = false
	a.addSaveToMCP = s.SourceKind != model.SourceKindLibrary
	a.addTarget = s.SourceFile
	if s.SourceKind == model.SourceKindLibrary {
		a.editTarget = "自建库：library.json"
	} else {
		a.editTarget = firstNonEmpty(s.SourceFile, "（没有来源文件，只能导入到库）")
	}
	a.addFormErr = ""
}

// editDialog 画编辑表单；写回 mcp.json 时再弹一次确认。
func (a *App) editDialog(c *ui.Context) {
	if a.editOpen {
		ok := feedback.Modal(c, &a.editOpen, feedback.ModalProps{
			Title:      "编辑 MCP server",
			Width:      640,
			OkText:     "保存",
			CancelText: "取消",
		}, func() {
			a.mcpFormBody(c, true)
		})
		if ok {
			a.submitEdit()
		}
	}

	if a.editConfirm {
		switch ui.AlertDialog(c, &a.editConfirm,
			"写回 mcp.json？",
			"将把 "+a.addID+" 合并回\n"+a.editTarget+"\n同 id 覆盖，其余条目不动；写前先备份。",
			"取消", "写入并备份") {
		case 1:
			a.performEdit()
		}
	}
}

// submitEdit 校验表单；写文件前先进入二次确认，写库直接保存。
func (a *App) submitEdit() {
	if _, err := a.parseAddForm(); err != nil {
		a.addFormErr = err.Error()
		a.editOpen = true
		return
	}
	if a.addSaveToMCP {
		a.editConfirm = true
		a.editOpen = false
		return
	}
	a.performEdit()
}

// performEdit 按原来源写回（库或源 mcp.json），完成后重新扫描并收敛网关。
func (a *App) performEdit() {
	srv, err := a.parseAddForm()
	if err != nil {
		a.addFormErr = err.Error()
		a.editOpen = true
		return
	}
	srv.SourceKind = a.editOriginal.SourceKind
	srv.SourceFile = a.editOriginal.SourceFile
	storeRef := a.deps.Store

	runAsync(a, "保存 "+srv.ID, func() (string, error) {
		if srv.SourceKind == model.SourceKindLibrary {
			_, err := storeRef.AddMCPServerToLibrary(srv)
			return "已保存到自建库", err
		}
		if srv.SourceFile == "" {
			return "", fmt.Errorf("%s 没有来源文件，无法写回", srv.ID)
		}
		_, err := storeRef.MergeMCPServerToFile(srv, srv.SourceFile)
		return "已写回 " + srv.SourceFile + "（先备份）", err
	}, func(msg string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.editOpen = false
		a.editConfirm = false
		a.succeed(msg)
		a.refreshLibrary()
		a.reload()
		a.syncGroups()
	})
}

// ---- 编辑 SKILL ------------------------------------------------------------

// openSkillEdit 读出 SKILL.md 原文，交给一个多行编辑器；保存时先备份到回收站。
func (a *App) openSkillEdit(s model.Skill) {
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}
	if s.Path == "" {
		a.fail(fmt.Errorf("%s 没有可读路径", s.ID))
		return
	}
	raw, err := os.ReadFile(s.Path)
	if err != nil {
		a.fail(fmt.Errorf("读取 %s 失败: %w", s.Path, err))
		return
	}
	a.skillOpen = true
	a.skillID = s.ID
	a.skillPath = s.Path
	a.skillText = string(raw)
	a.skillErr = ""
	a.skillSourceKind = s.SourceKind
}

// skillDialog 画 SKILL.md 编辑器。
func (a *App) skillDialog(c *ui.Context) {
	if !a.skillOpen {
		return
	}
	ok := feedback.Modal(c, &a.skillOpen, feedback.ModalProps{
		Title:      "编辑 SKILL · " + a.skillID,
		Width:      760,
		OkText:     "保存",
		CancelText: "取消",
	}, func() {
		ui.Column(c).Gap(8).Children(func() {
			display.Text(c, a.skillPath, display.TextProps{
				FontSize: 10, Code: true, Type: display.TextSecondary, Rows: 2,
			})
			field.TextArea(c, &a.skillText, field.TextAreaProps{
				MinRows: 16, MaxRows: 30,
			})
			display.Text(c, "保存前会把原文件复制到 <data>/trash；库条目的 name/description 会同步回库。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
			if a.skillErr != "" {
				feedback.Alert(c, "保存失败", feedback.AlertProps{Type: feedback.Error, Description: a.skillErr})
			}
		})
	})
	if ok {
		a.submitSkillEdit()
	}
}

// submitSkillEdit 先做一次 frontmatter 解析，解析不过就留在弹窗里改；
// 通过后写回原文件（旧版进回收站），库条目再同步元信息。
func (a *App) submitSkillEdit() {
	text := a.skillText
	if strings.TrimSpace(text) == "" {
		a.skillErr = "SKILL.md 内容不能为空"
		a.skillOpen = true
		return
	}
	if _, _, _, _, err := skillmd.ParseSkill([]byte(text)); err != nil {
		a.skillErr = "frontmatter 解析失败: " + err.Error()
		a.skillOpen = true
		return
	}

	id, path, kind := a.skillID, a.skillPath, a.skillSourceKind
	storeRef := a.deps.Store
	if storeRef == nil {
		a.skillErr = "没有可用的库"
		a.skillOpen = true
		return
	}

	runAsync(a, "保存 SKILL "+id, func() (string, error) {
		trash, err := storeRef.WriteSkillFile(path, []byte(text))
		if err != nil {
			return "", err
		}
		if kind == model.SourceKindLibrary {
			name, desc, _, _, perr := skillmd.ParseSkill([]byte(text))
			if perr == nil {
				_ = storeRef.UpdateSkillMeta(id, name, desc)
			}
		}
		return trash, nil
	}, func(trash string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.skillOpen = false
		msg := "已保存 " + id
		if trash != "" {
			msg += "；旧版在 " + trash
		}
		a.succeed(msg)
		a.refreshLibrary()
		a.reload()
	})
}

// ---- 移除确认 --------------------------------------------------------------

// confirmDialog 画移除前的确认框；确认后执行 askRemove 记下的动作。
func (a *App) confirmDialog(c *ui.Context) {
	if !a.confirmRemove {
		return
	}
	switch ui.AlertDialog(c, &a.confirmRemove, a.confirmTitle, a.confirmDesc, "取消", a.confirmOK) {
	case 1:
		act := a.confirmRemoveAction
		a.confirmRemoveAction = nil
		if act != nil {
			act()
		}
	}
	if !a.confirmRemove {
		a.confirmRemoveAction = nil
	}
}

// ---- 小工具 ----------------------------------------------------------------

// transportIndex 把 transport 映射成表单里的分段下标（与 parseAddForm 对应）。
func transportIndex(t string) int {
	switch t {
	case model.TransportHTTP:
		return 1
	case model.TransportSSE:
		return 2
	case model.TransportStream:
		return 3
	default:
		return 0
	}
}

// envLines 把 env 展成"每行 KEY=VALUE"，键名排序保证表单稳定。
func envLines(env map[string]string) string {
	if len(env) == 0 {
		return ""
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+env[k])
	}
	return strings.Join(lines, "\n")
}

// filepathSlash 把 Windows 反斜杠换成斜杠，给提示文字用。
func filepathSlash(p string) string {
	return strings.ReplaceAll(p, `\`, "/")
}
