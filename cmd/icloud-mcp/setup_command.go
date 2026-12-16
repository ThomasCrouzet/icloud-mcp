package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// setupUsage is the help text of the setup command.
const setupUsage = `usage: icloud-mcp setup [options]

Guided first run. It asks for the Apple ID and an app-specific password, checks
the credential with a read-only Calendar probe, stores the password, runs the
diagnostic, and offers a host configuration.

Options:
  --email APPLE_ID              Apple ID. Default ICLOUD_EMAIL.
  --preset NAME                 read-only (default), assistant, full, custom.
  --permissions TOKENS          Capability tokens of the custom preset. It
                                needs --preset custom.
  --mail-address ADDRESS        iCloud Mail address. It adds the Mail capability
                                to the read-only and assistant presets. Leave it
                                empty when the Apple ID has no iCloud Mail.
  --smtp-allowed-recipients L   Exact recipients. Required by mail.send.
  --default-tz ZONE             IANA zone for ICLOUD_MCP_DEFAULT_TZ.
  --store NAME                  auto (default), keychain, secret-service, file.
  --password-file PATH          Password file path of the file store.
  --host NAME                   Print this host configuration.
  --command PATH                Server binary path. Default this binary.
  --write                       Write a JSON host file. On a YAML or TOML
                                host it fails and prints the block to paste.
  --non-interactive             Use only flags and the environment. The
                                password is the first line of standard input.
`

// setupProbe, setupDoctor, and setupStore are the dependencies of the setup
// command. Tests replace them, so no test reaches the network or a store.
var (
	setupProbe  = probeCredential
	setupDoctor = func(env []onboard.Variable, secret string, stdout io.Writer) int {
		return runDoctorFromEnv(env, secret, stdout)
	}
	setupStore = onboard.StoreByName
)

// runSetupCommand runs "icloud-mcp setup". The exit status is 0 on success, 1
// on a failure, and 2 on a usage error.
func runSetupCommand(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(stderr)
	email := flags.String("email", "", "Apple ID")
	preset := flags.String("preset", "", "capability preset")
	permissions := flags.String("permissions", "", "capability tokens of the custom preset")
	mailAddress := flags.String("mail-address", "", "iCloud Mail address")
	recipients := flags.String("smtp-allowed-recipients", "", "exact allowed recipients")
	timezone := flags.String("default-tz", "", "IANA time zone for ICLOUD_MCP_DEFAULT_TZ")
	storeName := flags.String("store", onboard.CredentialStoreAuto, "secret store")
	passwordFile := flags.String("password-file", "", "password file path of the file store")
	host := flags.String("host", "", "host configuration to print")
	binaryFlag := flags.String("command", "", "server binary path")
	write := flags.Bool("write", false, "write the host configuration file")
	nonInteractive := flags.Bool("non-interactive", false, "read no answer")
	flags.Usage = func() { _, _ = io.WriteString(stderr, setupUsage) }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		_, _ = io.WriteString(stderr, setupUsage)
		return 2
	}
	if !permissionsFlagAllowed(flags, *preset, "setup", stderr) {
		return 2
	}
	command := strings.TrimSpace(*binaryFlag)
	if command == "" {
		resolved, err := os.Executable()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "icloud-mcp setup: cannot find the current binary path\n")
			return 1
		}
		command = resolved
	}
	store, err := setupStore(*storeName, *passwordFile)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp setup: %v\n", err)
		return 1
	}
	options := onboard.SetupOptions{
		In:                stdin,
		Out:               stdout,
		Err:               stderr,
		NonInteractive:    *nonInteractive,
		Email:             *email,
		PresetName:        *preset,
		CustomTokens:      *permissions,
		MailAddress:       *mailAddress,
		AllowedRecipients: *recipients,
		DefaultTimezone:   *timezone,
		Store:             store,
		Command:           command,
		HostName:          *host,
		Write:             *write,
		Probe:             setupProbe,
		Doctor:            func(env []onboard.Variable, secret string) int { return setupDoctor(env, secret, stdout) },
	}
	result, err := onboard.Run(options)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp setup: %v\n", err)
		return 1
	}
	if result.DoctorStatus != 0 {
		return 1
	}
	return 0
}

// probeCredential checks one Apple ID and app-specific password through the
// doctor Calendar probe. It reads no personal resource.
func probeCredential(email, password string) onboard.ProbeResult {
	values := map[string]string{
		"ICLOUD_EMAIL":           email,
		"ICLOUD_PASSWORD":        password,
		"ICLOUD_MCP_READ_ONLY":   "true",
		"ICLOUD_MCP_PERMISSIONS": "calendar.read",
	}
	cfg, err := config.LoadFrom(func(key string) string { return values[key] })
	if err != nil {
		return onboard.ProbeResult{Status: "disabled", Code: "configuration_error"}
	}
	domain := doctorProbe(cfg, "calendar")
	return onboard.ProbeResult{Status: domain.Status, Code: domain.ErrorCode}
}

// runDoctorFromEnv runs the read-only diagnostic of a generated environment.
// The credential source is replaced by the secret that setup just checked, so
// no secret store is read twice.
func runDoctorFromEnv(env []onboard.Variable, secret string, stdout io.Writer) int {
	values := make(map[string]string, len(env)+1)
	for _, variable := range env {
		values[variable.Name] = variable.Value
	}
	delete(values, "ICLOUD_MCP_CREDENTIAL_SOURCE")
	values["ICLOUD_PASSWORD"] = secret
	cfg, err := config.LoadFrom(func(key string) string { return values[key] })
	if err != nil {
		_, _ = fmt.Fprintf(stdout, "doctor: %s\n", err)
		return 1
	}
	// Setup reports the helper domains but does not fail on them: it writes the
	// profile before the signed helper is installed and authorized. It keeps the
	// network probe bound, because no helper answers yet.
	return runDoctorReport(cfg, "text", stdout, doctorProbe, 0, false)
}
