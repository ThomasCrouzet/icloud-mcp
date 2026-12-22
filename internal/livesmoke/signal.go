package livesmoke

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

// RunLocal runs the suite for a person at a terminal. It logs the run name
// before the first create, so that a resource left by a killed run is easy to
// find. SIGINT, SIGTERM, and SIGHUP stop the steps and start the cleanup. The
// signal registration stays active until the cleanup ends, so a second signal
// during the cleanup does not stop the process. SIGKILL cannot be caught: the
// run name in the log is the recovery path then.
func RunLocal(parent context.Context, services Services, runID string, logf func(format string, args ...any)) *Report {
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	logf("run %s: every resource of this run has a name that starts with %s; after a kill -9, delete by hand the resources with that name", runID, NamePrefix)
	report := Run(ctx, services, runID)
	if err := ctx.Err(); err != nil {
		report.record("run stopped before the end", err)
	}
	return report
}
