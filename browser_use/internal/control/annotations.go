package control

// ToolAnnotations are the MCP-style risk hints of one tool. The meaning follows
// the MCP ToolAnnotations fields: a read-only tool does not modify the page or
// the app, a destructive tool may lose state or data, an idempotent tool has no
// extra effect when repeated with the same arguments, and an open-world tool
// reaches external sites or files.
//
// They are declared next to the shared tool table rather than in internal/mcp
// so HTTP/MCP/CLI all describe the same tool the same way. internal/mcp turns
// them into mcp.ToolAnnotation when it registers the raw tools.
type ToolAnnotations struct {
	Title       string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	OpenWorld   bool
}

// toolAnnotations classifies every tool in Tools. A tool missing here falls
// back to the conservative MCP defaults in internal/mcp (not read-only,
// destructive, open-world), and TestToolAnnotations keeps the table complete.
var toolAnnotations = map[string]ToolAnnotations{
	"status":     {Title: "Browser status", ReadOnly: true, Idempotent: true},
	"tabs":       {Title: "Tabs", Destructive: true},
	"navigate":   {Title: "Navigate", Destructive: true, OpenWorld: true},
	"snapshot":   {Title: "Snapshot", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"read":       {Title: "Read page", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"script":     {Title: "Run script", Destructive: true, OpenWorld: true},
	"network":    {Title: "Network log", ReadOnly: true, OpenWorld: true},
	"console":    {Title: "Console log", ReadOnly: true, OpenWorld: true},
	"frames":     {Title: "Frames", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"files":      {Title: "Upload files", Destructive: true, OpenWorld: true},
	"cookies":    {Title: "Cookies", Destructive: true, OpenWorld: true},
	"screenshot": {Title: "Screenshot", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"scroll":     {Title: "Scroll", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"hover":      {Title: "Hover", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"eval":       {Title: "Evaluate JavaScript", Destructive: true, OpenWorld: true},
	"downloads":  {Title: "Downloads", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"dialogs":    {Title: "Dialogs", Destructive: true, OpenWorld: true},
	"click":      {Title: "Click", Destructive: true, OpenWorld: true},
	"type":       {Title: "Type", Destructive: true, OpenWorld: true},
	"select":     {Title: "Select option", Destructive: true, OpenWorld: true},
	"press":      {Title: "Press key", Destructive: true, OpenWorld: true},
	"wait":       {Title: "Wait", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"control":    {Title: "Control lease", Idempotent: true},
	"drag":       {Title: "Drag", Destructive: true, OpenWorld: true},
	"storage":    {Title: "Storage", Destructive: true, OpenWorld: true},
	"events":     {Title: "Events", ReadOnly: true, Idempotent: true, OpenWorld: true},
	"proxy":      {Title: "Proxy", ReadOnly: true, Idempotent: true, OpenWorld: true},
}

// ToolAnnotationsFor returns the annotations of name, or false when the tool is
// not classified. Callers should use conservative defaults for false.
func ToolAnnotationsFor(name string) (ToolAnnotations, bool) {
	ann, ok := toolAnnotations[name]
	return ann, ok
}
