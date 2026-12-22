package machelper

import (
	"context"
	"errors"
	"fmt"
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

// olderHelperHint names a cause that the client cannot see. A helper from a
// release before a domain exits at start when a launch names that domain.
const olderHelperHint = "; a helper from an older release can also exit at start, so install IcloudMcpHelper.app from the same release as the binary"

// authorizeSocketMessage tells the person at the Mac what to do when an
// authorize launch finds no socket.
const authorizeSocketMessage = "macOS helper socket did not appear in time; accept the macOS confirmation to open the app, then run the authorize command again" + olderHelperHint

// Bounds returns the bound of the LaunchServices open step of this launch, the
// bound of its socket wait, and the failure message of that wait. A zero
// OpenTimeout keeps the bounds of a tool call. An authorize launch waits for
// the person at the Mac, so its socket wait follows the command budget alone.
func (o LaunchOptions) Bounds() (open, poll time.Duration, message string) {
	open = openTimeout
	if o.OpenTimeout > 0 {
		open = o.OpenTimeout
	}
	if o.RequestAccess {
		return open, 0, authorizeSocketMessage
	}
	poll = socketPollLimit
	if o.OpenTimeout > 0 {
		poll = o.OpenTimeout
	}
	return open, poll, fmt.Sprintf("macOS helper socket did not appear within %d s", int(poll/time.Second)) + olderHelperHint
}

// WithOpenTimeout returns a launcher that starts its helper within the launch
// bounds of one command. The doctor and the helper status command use it: the
// first launch of a quarantined helper copy can exceed the open step of a tool
// call, and only those commands wait for it.
func WithOpenTimeout(launcher Launcher, timeout time.Duration) Launcher {
	return boundedLauncher{launcher: launcher, timeout: timeout}
}

// boundedLauncher sets the launch bounds of one command on every launch, and it
// forwards the release of an endpoint to the launcher that it wraps.
type boundedLauncher struct {
	launcher Launcher
	timeout  time.Duration
}

func (l boundedLauncher) Launch(ctx context.Context, options LaunchOptions) (Endpoint, error) {
	options.OpenTimeout = l.timeout
	return l.launcher.Launch(ctx, options)
}

func (l boundedLauncher) Release(endpoint Endpoint) {
	if releaser, ok := l.launcher.(interface{ Release(Endpoint) }); ok {
		releaser.Release(endpoint)
	}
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
