package app

// 本文件是「添加 MCP」表单：字段 → 校验 → 保存到自建库或合并进 mcp.json。

import (
	"context"
	"fmt"
	"strings"
	"time"

	"blackbear/internal/model"
	"blackbear/internal/probe"

	"github.com/egoist/mygo/ui"
	"github.com/lobehub/lobe-mygo/pkg/display"
	"github.com/lobehub/lobe-mygo/pkg/feedback"
	"github.com/lobehub/lobe-mygo/pkg/field"
	"github.com/lobehub/lobe-mygo/pkg/theme"
)

// openAddForm 重置并打开"添加 MCP"表单。
func (a *App) openAddForm() {
	a.addOpen = true
	a.addID = ""
	a.addTransIdx = 0
	a.addCommand = ""
	a.addArgs = ""
	a.addURL = ""
	a.addEnv = ""
	a.addEnabled = true
	a.addProbe = false
	a.addSaveToMCP = false
	a.addTarget = ""
	if len(a.cfg.MCPFiles) > 0 {
		a.addTarget = a.cfg.MCPFiles[0]
	}
	a.addFormErr = ""
}

// addDialog 画表单与写盘二次确认。
func (a *App) addDialog(c *ui.Context) {
	if a.addOpen {
		ok := feedback.Modal(c, &a.addOpen, feedback.ModalProps{
			Title:      "添加 MCP server",
			Width:      620,
			OkText:     "保存",
			CancelText: "取消",
		}, func() {
			a.mcpFormBody(c, false)
		})
		if ok {
			a.submitAdd()
		}
	}

	if a.addConfirm {
		switch ui.AlertDialog(c, &a.addConfirm,
			"写入 mcp.json？",
			"将把 id "+a.addID+" 合并进目标文件；已存在同 id 时覆盖该条，其余条目不动。写前先备份。",
			"取消", "写入并备份") {
		case 1:
			a.performAdd()
		}
	}
}

// mcpFormBody 是表单正文。edit=true 时由"编辑信息"复用：id 与保存目标是只读的，
// 其余字段（传输、命令/URL、env、启用状态）与添加表单一致。
func (a *App) mcpFormBody(c *ui.Context, edit bool) {
	ui.Column(c).Gap(10).Children(func() {
		if edit {
			display.Text(c, "保存到", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			display.Text(c, a.editTarget, display.TextProps{
				FontSize: 11, Code: true, Type: display.TextSecondary, Rows: 2,
			})
			display.Text(c, "id（不可修改：配置组按 id 引用）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			display.Text(c, a.addID, display.TextProps{FontSize: 12, Code: true, Strong: true})
		} else {
			display.Text(c, "保存到", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			ui.Checkbox(c, &a.addSaveToMCP, "写入 mcp.json（否则只进自建库）")
			if a.addSaveToMCP {
				field.Input(c, &a.addTarget, field.InputProps{Size: theme.Small, Placeholder: "目标 mcp.json 绝对路径"}).Grow(1)
				display.Text(c, "写盘前会备份目标文件为 *.bak-<时间戳>。",
					display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
			}

			display.Text(c, "id（唯一，kebab-case）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.Input(c, &a.addID, field.InputProps{Size: theme.Small, Placeholder: "my-server"})
		}

		display.Text(c, "传输", display.TextProps{FontSize: 11, Type: display.TextSecondary})
		ui.Segmented(c, &a.addTransIdx, "stdio", "HTTP", "SSE", "Streamable HTTP")

		if a.addTransIdx == 0 {
			display.Text(c, "命令", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.Input(c, &a.addCommand, field.InputProps{Size: theme.Small, Placeholder: "memmcp"})
			display.Text(c, "参数（每行一个）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.TextArea(c, &a.addArgs, field.TextAreaProps{MinRows: 2, MaxRows: 5, Placeholder: "-data\nD:\\mem"})
		} else {
			display.Text(c, "URL（缺省补 /mcp）", display.TextProps{FontSize: 11, Type: display.TextSecondary})
			field.Input(c, &a.addURL, field.InputProps{Size: theme.Small, Placeholder: "http://127.0.0.1:8788/mcp"})
			display.Text(c, "HTTP 探测不支持自定义 header / Bearer（V1 限制）。",
				display.TextProps{FontSize: 10, Type: display.TextSecondary, Rows: 2})
		}

		display.Text(c, "环境变量（每行 KEY=VALUE；列表与结果只显示键名）",
			display.TextProps{FontSize: 11, Type: display.TextSecondary})
		field.TextArea(c, &a.addEnv, field.TextAreaProps{MinRows: 2, MaxRows: 5, Placeholder: "TOKEN=xxx\nMEM_DB=D:\\mem\\mem_go.db"})

		if edit {
			ui.Checkbox(c, &a.addEnabled, "启用这个 server")
		} else {
			ui.Row(c).Gap(16).Children(func() {
				ui.Checkbox(c, &a.addEnabled, "创建后启用")
				ui.Checkbox(c, &a.addProbe, "保存后探测一次")
			})
		}

		if a.addFormErr != "" {
			feedback.Alert(c, "表单有误", feedback.AlertProps{Type: feedback.Error, Description: a.addFormErr})
		}
	})
}

// submitAdd 校验表单；写 mcp.json 时先弹二次确认。
func (a *App) submitAdd() {
	if _, err := a.parseAddForm(); err != nil {
		a.addFormErr = err.Error()
		a.addOpen = true
		return
	}
	if a.addSaveToMCP {
		if strings.TrimSpace(a.addTarget) == "" {
			a.addFormErr = "写入 mcp.json 需要填目标路径"
			a.addOpen = true
			return
		}
		a.addConfirm = true
		a.addOpen = false
		return
	}
	a.performAdd()
}

// parseAddForm 把表单字段转成一条 MCPServer，并做本地校验。
func (a *App) parseAddForm() (model.MCPServer, error) {
	id := strings.TrimSpace(a.addID)
	if !model.ValidGroupID(id) {
		return model.MCPServer{}, fmt.Errorf("id 不合法：只允许 1..32 位小写字母、数字、- 与 _")
	}

	srv := model.MCPServer{ID: id, Enabled: &a.addEnabled}

	// 表单的分段顺序与 transportIndex 对应：stdio / HTTP / SSE / Streamable HTTP。
	transports := []string{
		model.TransportStdio,
		model.TransportHTTP,
		model.TransportSSE,
		model.TransportStream,
	}
	idx := a.addTransIdx
	if idx < 0 || idx >= len(transports) {
		idx = 0
	}
	srv.Transport = transports[idx]

	if srv.Transport == model.TransportStdio {
		srv.Command = strings.TrimSpace(a.addCommand)
		if srv.Command == "" {
			return model.MCPServer{}, fmt.Errorf("stdio 传输必须填命令")
		}
		for _, line := range strings.Split(a.addArgs, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				srv.Args = append(srv.Args, line)
			}
		}
	} else {
		srv.URL = strings.TrimSpace(a.addURL)
		if srv.URL == "" {
			return model.MCPServer{}, fmt.Errorf("%s 传输必须填 URL", srv.Transport)
		}
		if !strings.HasPrefix(srv.URL, "http://") && !strings.HasPrefix(srv.URL, "https://") {
			return model.MCPServer{}, fmt.Errorf("URL 必须以 http:// 或 https:// 开头")
		}
	}

	env, err := parseEnvLines(a.addEnv)
	if err != nil {
		return model.MCPServer{}, err
	}
	srv.Env = env

	if a.addSaveToMCP && strings.TrimSpace(a.addTarget) == "" {
		return model.MCPServer{}, fmt.Errorf("写入 mcp.json 需要填目标路径")
	}
	return srv, nil
}

// parseEnvLines 解析 KEY=VALUE 行；空行跳过，键不能为空。
func parseEnvLines(raw string) (map[string]string, error) {
	out := map[string]string{}
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("第 %d 行环境变量缺少 =：%q", i+1, line)
		}
		k = strings.TrimSpace(k)
		if k == "" {
			return nil, fmt.Errorf("第 %d 行环境变量键为空", i+1)
		}
		out[k] = strings.TrimSpace(v)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// performAdd 执行写入（库或 mcp.json），可选探测一次。
func (a *App) performAdd() {
	srv, err := a.parseAddForm()
	if err != nil {
		a.addFormErr = err.Error()
		a.addOpen = true
		return
	}
	if a.deps.Store == nil {
		a.fail(fmt.Errorf("没有可用的库"))
		return
	}

	saveToMCP := a.addSaveToMCP
	target := strings.TrimSpace(a.addTarget)
	probeAfter := a.addProbe
	probeTimeout := time.Duration(a.cfg.ProbeTimeoutSec) * time.Second
	storeRef := a.deps.Store

	runAsync(a, "保存 MCP "+srv.ID, func() (string, error) {
		var updated bool
		var err error
		if saveToMCP {
			updated, err = storeRef.MergeMCPServerToFile(srv, target)
		} else {
			updated, err = storeRef.AddMCPServerToLibrary(srv)
		}
		if err != nil {
			return "", err
		}
		msg := "已保存到自建库"
		if saveToMCP {
			msg = "已写入 " + target + "（先备份）"
		}
		if updated {
			msg += "（覆盖同 id 条目）"
		}
		if probeAfter {
			res, perr := probe.Probe(context.Background(), srv, probeTimeout)
			if perr != nil {
				return msg + "；探测失败：" + perr.Error(), nil
			}
			msg += fmt.Sprintf("；探测成功：%d 个工具（%dms）", len(res.Tools), res.MS)
		}
		return msg, nil
	}, func(msg string, err error) {
		if err != nil {
			a.fail(err)
			return
		}
		a.addOpen = false
		a.addConfirm = false
		a.succeed(msg)
		a.reload()
		a.syncGroups()
	})
}
