package machelper

import (
	"context"
	"errors"
	"path/filepath"
	"time"
)

// errSocketMissing reports that the poll limit passed before a helper socket
// appeared. The launcher turns it into an *Error with a message for its mode.
var errSocketMissing = errors.New("helper socket did not appear")

// helperCandidate is one place where the discovery looks for the helper app.
type helperCandidate struct {
	path string
	// deprecated is true for the previous app name.
	deprecated bool
}

// helperCandidates returns the paths that the discovery tries, in order: the
// path in the current variable, the path in the deprecated variable, then each
// directory with the current app name before the deprecated app name.
func helperCandidates(env, deprecatedEnv string, directories []string) ([]helperCandidate, error) {
	var candidates []helperCandidate
	if env != "" {
		if !filepath.IsAbs(env) {
			return nil, Unavailable(ReasonHelperNotFound, HelperEnvVar+" must be an absolute path")
		}
		candidates = append(candidates, helperCandidate{path: filepath.Clean(env)})
	}
	if deprecatedEnv != "" {
		if !filepath.IsAbs(deprecatedEnv) {
			return nil, Unavailable(ReasonHelperNotFound, DeprecatedHelperEnvVar+" must be an absolute path")
		}
		candidates = append(candidates, helperCandidate{path: filepath.Clean(deprecatedEnv), deprecated: true})
	}
	for _, name := range []string{HelperBundleName, DeprecatedHelperBundleName} {
		for _, dir := range directories {
			candidates = append(candidates, helperCandidate{
				path:       filepath.Join(dir, name),
				deprecated: name == DeprecatedHelperBundleName,
			})
		}
	}
	return candidates, nil
}

// validateDomains refuses a launch that names no domain or a name that the
// helper protocol cannot carry.
func validateDomains(domains []string) error {
	if len(domains) == 0 {
		return &Error{Code: CodeInternal, Message: "a helper launch needs at least one domain"}
	}
	seen := map[string]bool{}
	for _, domain := range domains {
		if !validDomainName(domain) {
			return &Error{Code: CodeInternal, Message: "a helper launch domain name is not lower-case"}
		}
		if seen[domain] {
			return &Error{Code: CodeInternal, Message: "a helper launch domain is repeated"}
		}
		seen[domain] = true
	}
	return nil
}

// validDomainName accepts 1 to 64 lower-case letters, digits, and underscores,
// the shape that the helper envelope accepts.
func validDomainName(value string) bool {
	if value == "" || len(value) > 64 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// socketPollPlan returns the poll limit and the failure message of one launch.
// An authorize launch waits for the person at the Mac, so it polls for the
// whole command budget and reports that the confirmation can be on screen. A
// tool call never waits for a dialog: it gives up after five seconds.
func socketPollPlan(requestAccess bool) (time.Duration, string) {
	if requestAccess {
		return 0, "macOS helper socket did not appear in time; accept the macOS confirmation to open the app, then run the authorize command again"
	}
	return socketPollLimit, "macOS helper socket did not appear within 5 s"
}

// pollForSocket calls probe until it returns true, the limit passes, or the
// context ends. A zero limit waits for the context alone.
func pollForSocket(ctx context.Context, socket string, limit time.Duration, probe func(string) bool) error {
	var expired <-chan time.Time
	if limit > 0 {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		expired = timer.C
	}
	ticker := time.NewTicker(socketPollStep)
	defer ticker.Stop()
	for {
		if probe(socket) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ContextError(ctx)
		case <-expired:
			return errSocketMissing
		case <-ticker.C:
		}
	}
}
