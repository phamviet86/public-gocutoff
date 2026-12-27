// Package mcpsrv exposes the clock tool over MCP.
package mcpsrv

import (
	"context"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// NewServer returns the MCP server with its tools.
func NewServer() *server.MCPServer {
	s := server.NewMCPServer("clock", "1.0.0", server.WithToolCapabilities(false))
	s.AddTool(mcp.NewTool("now", mcp.WithDescription("Current time")), now)
	return s
}

func now(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	return mcp.NewToolResultText(time.Now().UTC().Format(time.RFC3339)), nil
}
