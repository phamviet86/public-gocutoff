package mcpsrv

import (
	"log/slog"
	"net/http"

	"github.com/mark3labs/mcp-go/server"
)

// Handler serves s over streamable HTTP and sends transport logs to logger.
func Handler(s *server.MCPServer, logger *slog.Logger) http.Handler {
	return server.NewStreamableHTTPServer(s, server.WithStateLess(true), server.WithStreamableHTTPLogger(logger))
}
