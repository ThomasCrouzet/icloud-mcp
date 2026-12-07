package mcptools

import (
	"context"
	"fmt"
	"os"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/security"
)

// RecoverRedactMiddleware catches panics from tool handlers and returns a
// redacted error CallToolResult.
//
// RedactingWriter protects stderr only. A panic can contain a secret and reach
// stdout through server.WithRecovery. This middleware redacts the panic before
// JSON-RPC serializes it. See redaction_test.go for the hostile error case.
//
// It also writes one line to stderr, so an operator can see that a handler
// panicked. The line names the tool and the panic type only: no argument value
// and no panic text, so it cannot carry a secret.
//
// Register this middleware after the other server middlewares. Its recover
// call must be closest to the handler. Keep server.WithRecovery as a second
// safety layer. See cmd/icloud-mcp/main.go for the registration order.
func RecoverRedactMiddleware(red *security.Redactor) server.ToolHandlerMiddleware {
	return func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
			defer func() {
				if r := recover(); r != nil {
					logPanicTrace(red, req.Params.Name, r)
					// Do not send panic text to stdout when the redactor is missing.
					if red == nil {
						result = mcp.NewToolResultError(`{"code":"internal_error","message":"internal error"}`)
					} else {
						result = errResult(red, "internal error", fmt.Errorf("%v", r))
					}
					err = nil
				}
			}()
			return next(ctx, req)
		}
	}
}

// logPanicTrace writes the operator line for one recovered panic. The panic
// type and the tool name are the only fields, and the line passes through the
// redactor, so a configured secret can never appear even if the panic value
// type prints one.
func logPanicTrace(red *security.Redactor, tool string, value any) {
	line := fmt.Sprintf("tool panic recovered: tool=%s panic_type=%T\n", shortTraceField(tool, 64), value)
	if red != nil {
		line = red.Redact(line)
	}
	_, _ = os.Stderr.WriteString(line)
}

// shortTraceField bounds one field of the trace line to plain ASCII.
func shortTraceField(value string, limit int) string {
	bounded := make([]rune, 0, limit)
	for _, current := range value {
		if len(bounded) == limit {
			break
		}
		if current < 0x20 || current > 0x7e || current == ' ' {
			current = '?'
		}
		bounded = append(bounded, current)
	}
	if len(bounded) == 0 {
		return "-"
	}
	return string(bounded)
}
