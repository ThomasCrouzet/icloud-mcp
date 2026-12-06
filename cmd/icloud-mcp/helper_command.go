package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// helperAuthorizeTimeout bounds the authorize command of one domain. The
// budget covers the macOS confirmation to open a downloaded app, the privacy
// dialog, and the helper answer, so the person at the Mac has time to read
// them. A tool call keeps its own 25 s deadline and never waits for a dialog.
const helperAuthorizeTimeout = 120 * time.Second

// helperAuthorizeWaiting asks the person at the Mac to answer the dialogs.
const helperAuthorizeWaiting = "icloud-mcp helper authorize: waiting for the macOS helper; accept the confirmation and the privacy dialog on the Mac"

// helperStatusTimeout bounds the status command of one domain. It covers the
// first launch of the helper and the status exchange.
const helperStatusTimeout = 30 * time.Second

// helperDevBuildWarning names a development build that accepts an ad hoc
// signed helper. Such a build must never ship.
const helperDevBuildWarning = "development build: the macOS helper check accepts only the ad hoc helper with the cdhash in ICLOUD_MCP_DEV_HELPER_CDHASH, not the team certificate; do not use this binary outside development"

// helpersUsage is the usage line of the helper command.
const helpersUsage = "usage: icloud-mcp helper authorize [reminders|photos|drive] | icloud-mcp helper status"

// remindersDevBuild reports a development build that accepts an ad hoc signed
// helper.
func remindersDevBuild() bool { return reminders.DevAdhocHelper }

// helperClient is the part of a domain client that the authorize and status
// commands use.
type helperClient interface {
	RequestAccess(ctx context.Context) (helperclient.Status, error)
	Status(ctx context.Context) (helperclient.Status, error)
}

// helperDomain names one domain that the helper serves and builds its client.
type helperDomain struct {
	name      string
	supported func() bool
	newClient func() helperClient
	// newAuthorizeClient builds a client whose helper starts with
	// --request-access. The helper refuses the access request otherwise.
	newAuthorizeClient func() helperClient
}

// helperDomains returns the domains that this helper build serves. The
// authorize and status commands accept these names.
func helperDomains() []helperDomain {
	return []helperDomain{
		{
			name:               machelper.DomainReminders,
			supported:          reminders.Supported,
			newClient:          func() helperClient { return reminders.NewDefaultClient() },
			newAuthorizeClient: func() helperClient { return reminders.NewAuthorizeClient() },
		},
		{
			name:               driveDomain,
			supported:          helperclient.Supported,
			newClient:          func() helperClient { return drive.NewDefaultClient() },
			newAuthorizeClient: func() helperClient { return drive.NewAuthorizeClient() },
		},
		{
			name:               photosDomain,
			supported:          helperclient.Supported,
			newClient:          func() helperClient { return photos.NewDefaultClient() },
			newAuthorizeClient: func() helperClient { return photos.NewAuthorizeClient() },
		},
	}
}

// Domain names of the helper command. Each one matches the wire name that the
// helper serves.
const (
	driveDomain  = "drive"
	photosDomain = "photos"
)

// runHelperCommand runs "icloud-mcp helper <subcommand> [domain]". It needs no
// Apple ID configuration.
func runHelperCommand(args []string, stdout, stderr io.Writer) int {
	domains, subcommand, exit := selectHelperDomains(args, stderr)
	if exit >= 0 {
		return exit
	}
	if remindersDevBuild() {
		_, _ = fmt.Fprintln(stderr, helperDevBuildWarning)
	}
	return runHelperDomains(context.Background(), subcommand, domains, stdout, stderr)
}

// selectHelperDomains parses the subcommand and the optional domain argument.
// It returns exit -1 when the command can run.
func selectHelperDomains(args []string, stderr io.Writer) ([]helperDomain, string, int) {
	table := helperDomains()
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, helpersUsage)
		return nil, "", 2
	}
	subcommand := args[0]
	if subcommand != "authorize" && subcommand != "status" {
		_, _ = fmt.Fprintln(stderr, helpersUsage)
		return nil, "", 2
	}
	if len(args) > 2 {
		_, _ = fmt.Fprintln(stderr, helpersUsage)
		return nil, "", 2
	}
	if len(args) == 2 {
		for _, domain := range table {
			if domain.name == args[1] {
				return []helperDomain{domain}, subcommand, -1
			}
		}
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper: %q is not a domain of this helper\n%s\n", args[1], helpersUsage)
		return nil, "", 2
	}
	return table, subcommand, -1
}

// runHelperDomains runs the subcommand for every selected domain. The exit
// status is zero only when every domain succeeds.
func runHelperDomains(ctx context.Context, subcommand string, domains []helperDomain, stdout, stderr io.Writer) int {
	exit := 0
	for _, domain := range domains {
		var code int
		if subcommand == "authorize" {
			code = runHelperAuthorize(ctx, domain, stdout, stderr)
		} else {
			code = runHelperStatus(ctx, domain, stdout, stderr)
		}
		if code != 0 && exit == 0 {
			exit = code
		}
	}
	return exit
}

// helperStatusOutput is the JSON document of one domain.
type helperStatusOutput struct {
	Domain string `json:"domain"`
	helperclient.Status
}

// helperFailure is the JSON document of a failed authorize or status call.
type helperFailure struct {
	Domain  string `json:"domain"`
	Code    string `json:"code"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message"`
}

// runHelperAuthorize starts the helper with --request-access, waits for the
// answer, and prints the final status as JSON. It exits 0 only with full
// access.
func runHelperAuthorize(ctx context.Context, domain helperDomain, stdout, stderr io.Writer) int {
	if !domain.supported() {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper authorize: the %s domain needs macOS 14 or later with the signed helper; this build cannot run it\n", domain.name)
		return 1
	}
	ctx, cancel := context.WithTimeout(ctx, helperAuthorizeTimeout)
	defer cancel()
	client := domain.newAuthorizeClient()
	if closer, ok := client.(interface{ Close() }); ok {
		defer closer.Close()
	}
	_, _ = fmt.Fprintln(stderr, helperAuthorizeWaiting)
	status, err := client.RequestAccess(ctx)
	if err != nil {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		failure := helperFailure{Domain: domain.name, Code: string(reminders.CodeInternal), Message: "macOS helper authorization failed"}
		if typed := reminders.AsError(err); typed != nil {
			failure = helperFailure{Domain: domain.name, Code: string(typed.Code), Reason: typed.Reason, Message: typed.Message}
		}
		_ = encoder.Encode(failure)
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper authorize: no %s access\n", domain.name)
		return 1
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(helperStatusOutput{Domain: domain.name, Status: status})
	if status.Authorization != reminders.AuthorizationFullAccess {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper authorize: %s access is not granted; check System Settings, Privacy and Security\n", domain.name)
		return 1
	}
	return 0
}

// runHelperStatus prints the helper status of one domain as JSON without
// asking for access. It exits 0 when the helper answers.
func runHelperStatus(ctx context.Context, domain helperDomain, stdout, stderr io.Writer) int {
	if !domain.supported() {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper status: the %s domain needs macOS 14 or later with the signed helper; this build cannot run it\n", domain.name)
		return 1
	}
	ctx, cancel := context.WithTimeout(ctx, helperStatusTimeout)
	defer cancel()
	client := domain.newClient()
	if closer, ok := client.(interface{ Close() }); ok {
		defer closer.Close()
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	status, err := client.Status(ctx)
	if err != nil {
		failure := helperFailure{Domain: domain.name, Code: string(reminders.CodeInternal), Message: "macOS helper status failed"}
		if typed := reminders.AsError(err); typed != nil {
			failure = helperFailure{Domain: domain.name, Code: string(typed.Code), Reason: typed.Reason, Message: typed.Message}
		}
		_ = encoder.Encode(failure)
		_, _ = fmt.Fprintf(stderr, "icloud-mcp helper status: the %s helper did not answer\n", domain.name)
		return 1
	}
	_ = encoder.Encode(helperStatusOutput{Domain: domain.name, Status: status})
	return 0
}
