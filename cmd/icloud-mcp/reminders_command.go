package main

import (
	"context"
	"fmt"
	"io"

	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
)

// remindersCommandDeprecation names the replacement of the old command.
const remindersCommandDeprecation = `icloud-mcp: warning: "icloud-mcp reminders authorize" is deprecated; use "icloud-mcp helper authorize reminders"`

// runRemindersCommand runs the deprecated "icloud-mcp reminders authorize". It
// keeps working for one release and prints a deprecation line on stderr.
func runRemindersCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "authorize" {
		_, _ = fmt.Fprintln(stderr, "usage: icloud-mcp reminders authorize")
		return 2
	}
	_, _ = fmt.Fprintln(stderr, remindersCommandDeprecation)
	for _, domain := range helperDomains() {
		if domain.name != machelper.DomainReminders {
			continue
		}
		if remindersDevBuild() {
			_, _ = fmt.Fprintln(stderr, helperDevBuildWarning)
		}
		return runHelperAuthorize(context.Background(), domain, stdout, stderr)
	}
	_, _ = fmt.Fprintln(stderr, "icloud-mcp reminders authorize: this build has no Reminders helper domain")
	return 1
}
