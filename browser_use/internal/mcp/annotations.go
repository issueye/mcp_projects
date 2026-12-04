package mcp

import (
	"browseruse/internal/control"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// registerRawToolWithAnnotations is registerRawTool plus the MCP risk hints that
// let hosts auto-approve read-only tools and ask before destructive ones. The
// hints come from the shared control table so HTTP, MCP and CLI describe the
// same tool the same way.
func registerRawToolWithAnnotations(s *server.MCPServer, t *Tool, h server.ToolHandlerFunc) {
	tool := mcpgo.NewToolWithRawSchema(t.Name, t.Description, t.Schema)
	if ann, ok := control.ToolAnnotationsFor(t.Name); ok {
		readOnly, destructive := ann.ReadOnly, ann.Destructive
		idempotent, openWorld := ann.Idempotent, ann.OpenWorld
		tool.Annotations = mcpgo.ToolAnnotation{
			Title:           ann.Title,
			ReadOnlyHint:    &readOnly,
			DestructiveHint: &destructive,
			IdempotentHint:  &idempotent,
			OpenWorldHint:   &openWorld,
		}
	}
	s.AddTool(tool, h)
}
