//go:build windows

package mcp

// toolAnnotations 给工具表里的每个工具标上 MCP 风险语义（与 browser-use 的
// internal/control/annotations.go 同构）：宿主据此自动放行只读工具，对会改动
// 桌面、剪贴板或宏的工具先问一次。
//
// 判据沿用 MCP ToolAnnotations 的定义：readOnly 表示不改动环境；destructive
// 表示可能丢状态或数据；idempotent 表示同参重放无额外效果；openWorld 表示会
// 碰到本程序之外的东西（其它窗口 / 应用 / 网站）。表里的每一条都由
// TestToolAnnotations 校验，漏一个工具就失败。
var toolAnnotations = map[string]ToolAnnotations{
	// 只读的观察面：截图、窗口与蒙板预览、宏列表与源码，以及不改变局面的等待。
	"screen_info":    {Title: "Screen info", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"screenshot":     {Title: "Screenshot", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"list_windows":   {Title: "List windows", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"mask_preview":   {Title: "Mask preview", ReadOnly: true, Idempotent: true},
	"list_macros":    {Title: "List macros", ReadOnly: true, Idempotent: true},
	"macro_script":   {Title: "Macro as script", ReadOnly: true, Idempotent: true},
	"wait":           {Title: "Wait", ReadOnly: true, Idempotent: true},
	"move":           {Title: "Move pointer", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"scroll":         {Title: "Scroll", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"outline_window": {Title: "Outline window", Idempotent: true, OpenWorld: true},

	// 只改动本程序自己的蒙板 / 录制 / 暂停状态：写，但不会毁掉用户的数据。
	"mask":         {Title: "Draw mask"},
	"clear_mask":   {Title: "Clear mask", Idempotent: true},
	"pause":        {Title: "Pause agent", Idempotent: true},
	"resume":       {Title: "Resume agent", Idempotent: true},
	"record_start": {Title: "Start recording"},
	"record_stop":  {Title: "Stop recording"},
	"focus_window": {Title: "Focus window", Idempotent: true, OpenWorld: true},

	// 会替用户改东西的：注入输入、写剪贴板、跑脚本、回放或删除宏。
	"click":        {Title: "Click", Destructive: true, OpenWorld: true},
	"drag":         {Title: "Drag", Destructive: true, OpenWorld: true},
	"type":         {Title: "Type text", Destructive: true, OpenWorld: true},
	"key":          {Title: "Press keys", Destructive: true, OpenWorld: true},
	"clipboard":    {Title: "Clipboard", Destructive: true, OpenWorld: true},
	"run_script":   {Title: "Run script", Destructive: true, OpenWorld: true},
	"run_macro":    {Title: "Run macro", Destructive: true, OpenWorld: true},
	"delete_macro": {Title: "Delete macro", Destructive: true, Idempotent: true},
	"batch":        {Title: "Batch actions", Destructive: true, OpenWorld: true},
}

// annotationsOf 返回 name 的风险标注；未分类的工具返回 nil，按协议缺省
// （非只读、可能破坏）对待。TestToolAnnotations 保证表不缺项。
func annotationsOf(name string) *ToolAnnotations {
	ann, ok := toolAnnotations[name]
	if !ok {
		return nil
	}
	return &ann
}
