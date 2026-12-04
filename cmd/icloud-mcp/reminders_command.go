package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// remindersAuthorizeTimeout bounds the authorize command. The helper waits
// at most 20 s for the person at the Mac.
const remindersAuthorizeTimeout = 30 * time.Second

// remindersDevBuildWarning names a development build that accepts an ad hoc
// signed helper. Such a build must never ship.
const remindersDevBuildWarning = "development build: the Reminders helper check accepts only the ad hoc helper with the cdhash in ICLOUD_MCP_DEV_HELPER_CDHASH, not the team certificate; do not use this binary outside development"

type remindersAuthorizer interface {
	RequestAccess(ctx context.Context) (reminders.Status, error)
}

// runRemindersCommand runs "icloud-mcp reminders <subcommand>". It needs no
// Apple ID configuration.
func runRemindersCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "authorize" {
		_, _ = fmt.Fprintln(stderr, "usage: icloud-mcp reminders authorize")
		return 2
	}
	if reminders.DevAdhocHelper {
		_, _ = fmt.Fprintln(stderr, remindersDevBuildWarning)
	}
	return runRemindersAuthorize(context.Background(), reminders.Supported(), func() remindersAuthorizer {
		return reminders.NewAuthorizeClient()
	}, stdout, stderr)
}

type authorizeFailure struct {
	Code    string `json:"code"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message"`
}

// runRemindersAuthorize starts the helper with --request-access, waits for
// the answer, and prints the final status as JSON. It exits 0 only with full
// access.
func runRemindersAuthorize(ctx context.Context, supported bool, newClient func() remindersAuthorizer, stdout, stderr io.Writer) int {
	if !supported {
		_, _ = fmt.Fprintln(stderr, "icloud-mcp reminders authorize: Reminders need macOS 14 or later with the signed helper; this build cannot run it")
		return 1
	}
	ctx, cancel := context.WithTimeout(ctx, remindersAuthorizeTimeout)
	defer cancel()
	client := newClient()
	if closer, ok := client.(interface{ Close() }); ok {
		defer closer.Close()
	}
	status, err := client.RequestAccess(ctx)
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	if err != nil {
		failure := authorizeFailure{Code: string(reminders.CodeInternal), Message: "Reminders authorization failed"}
		if typed := reminders.AsError(err); typed != nil {
			failure = authorizeFailure{Code: string(typed.Code), Reason: typed.Reason, Message: typed.Message}
		}
		_ = encoder.Encode(failure)
		_, _ = fmt.Fprintln(stderr, "icloud-mcp reminders authorize: no Reminders access")
		return 1
	}
	_ = encoder.Encode(status)
	if status.Authorization != reminders.AuthorizationFullAccess {
		_, _ = fmt.Fprintln(stderr, "icloud-mcp reminders authorize: Reminders access is not granted; check System Settings, Privacy and Security, Reminders")
		return 1
	}
	return 0
}
