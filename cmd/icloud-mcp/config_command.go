package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/ThomasCrouzet/icloud-mcp/internal/onboard"
)

// configUsage is the help text of the config command.
const configUsage = `usage: icloud-mcp config --host NAME [options]

Print the exact host configuration block for this binary and one preset.
Options:
  --host NAME                   claude-code, claude-desktop, hermes, codex,
                                cursor, vscode, zed, generic.
  --preset NAME                 read-only (default), assistant, full, custom.
  --email APPLE_ID              Apple ID. Default ICLOUD_EMAIL.
  --mail-address ADDRESS        iCloud Mail address. It adds the Mail capability
                                to the read-only and assistant presets.
  --permissions TOKENS          Capability tokens of the custom preset. It
                                needs --preset custom.
  --smtp-allowed-recipients L   Exact recipients. Required by mail.send.
  --resource-scopes VALUE       Resource scopes for ICLOUD_MCP_RESOURCE_SCOPES.
  --default-tz ZONE             IANA zone for ICLOUD_MCP_DEFAULT_TZ.
  --credential-source VALUE     keychain, secret-service, or file:PATH.
  --password-file PATH          Password file path of the file store.
  --command PATH                Server binary path. Default this binary.
  --explain                     Print the effective capabilities of the
                                configuration instead of the host block. It
                                reads no store, opens no connection, and writes
                                no file. Refused with --write.
  --write                       Merge the block into the host file after a
                                timestamped backup. JSON hosts only.
`

// permissionsFlagAllowed reports whether the --permissions flag fits the
// preset. Only the custom preset reads the flag, so any other preset, the
// default included, refuses it instead of ignoring it.
func permissionsFlagAllowed(flags *flag.FlagSet, preset, command string, stderr io.Writer) bool {
	set := false
	flags.Visit(func(f *flag.Flag) { set = set || f.Name == "permissions" })
	if !set || preset == onboard.CustomPresetName {
		return true
	}
	_, _ = fmt.Fprintf(stderr, "icloud-mcp %s: --permissions needs --preset custom\n", command)
	return false
}

// runConfigCommand runs "icloud-mcp config".
func runConfigCommand(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("config", flag.ContinueOnError)
	flags.SetOutput(stderr)
	host := flags.String("host", "", "host name")
	preset := flags.String("preset", "", "capability preset")
	permissions := flags.String("permissions", "", "capability tokens of the custom preset")
	email := flags.String("email", "", "Apple ID")
	mailAddress := flags.String("mail-address", "", "iCloud Mail address")
	recipients := flags.String("smtp-allowed-recipients", "", "exact allowed recipients")
	resourceScopes := flags.String("resource-scopes", "", "resource scopes value")
	timezone := flags.String("default-tz", "", "IANA time zone for ICLOUD_MCP_DEFAULT_TZ")
	credentialSource := flags.String("credential-source", "", "credential source value")
	passwordFile := flags.String("password-file", "", "password file path of the file store")
	command := flags.String("command", "", "server binary path")
	explain := flags.Bool("explain", false, "explain the effective capabilities")
	write := flags.Bool("write", false, "write the host file")
	flags.Usage = func() { _, _ = io.WriteString(stderr, configUsage) }
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || strings.TrimSpace(*host) == "" {
		_, _ = io.WriteString(stderr, configUsage)
		return 2
	}
	if !permissionsFlagAllowed(flags, *preset, "config", stderr) {
		return 2
	}
	if *explain && *write {
		_, _ = fmt.Fprintln(stderr, "icloud-mcp config: --explain refuses --write")
		return 2
	}

	appleID := strings.TrimSpace(*email)
	if appleID == "" {
		appleID = strings.TrimSpace(os.Getenv("ICLOUD_EMAIL"))
	}
	if appleID == "" {
		_, _ = fmt.Fprintln(stderr, "icloud-mcp config: set --email or ICLOUD_EMAIL")
		return 2
	}
	source := strings.TrimSpace(*credentialSource)
	if source == "" {
		defaultSource, err := onboard.DefaultCredentialSource(*passwordFile)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "icloud-mcp config: %v\n", err)
			return 1
		}
		source = defaultSource
	}
	binary := strings.TrimSpace(*command)
	if binary == "" {
		resolved, err := os.Executable()
		if err != nil {
			_, _ = fmt.Fprintln(stderr, "icloud-mcp config: cannot find the current binary path")
			return 1
		}
		binary = resolved
	}
	generated, err := onboard.Generate(onboard.GenerateOptions{
		HostName:          *host,
		PresetName:        *preset,
		CustomTokens:      *permissions,
		AppleID:           appleID,
		MailAddress:       strings.TrimSpace(*mailAddress),
		CredentialSource:  source,
		AllowedRecipients: *recipients,
		DefaultTimezone:   *timezone,
		Command:           binary,
	})
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp config: %v\n", err)
		return 1
	}
	if scopes := strings.TrimSpace(*resourceScopes); scopes != "" {
		extended, err := onboard.WithVariable(generated, onboard.Variable{
			Name: "ICLOUD_MCP_RESOURCE_SCOPES", Value: scopes,
		})
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "icloud-mcp config: %v\n", err)
			return 1
		}
		generated = extended
	}
	if generated.Preset.CopiesAppleIDToMail(*mailAddress) {
		_, _ = fmt.Fprintln(stderr, onboard.MailAddressCopyNote)
	}
	if *explain {
		return runConfigExplain(generated, runtime.GOOS, stdout, stderr)
	}
	_, _ = io.WriteString(stdout, generated.Block)
	if generated.Host.Note != "" {
		_, _ = fmt.Fprintf(stdout, "\n%s\n", generated.Host.Note)
	}
	home, _ := os.UserHomeDir()
	path := generated.Host.DocumentedPath(home, "")
	if !*write {
		if path == "" {
			_, _ = fmt.Fprintf(stdout, "\nNo documented file location for %s. Paste the block.\n", generated.Host.Title)
		} else {
			_, _ = fmt.Fprintf(stdout, "\nDocumented file: %s\n", path)
		}
		return 0
	}
	written, backup, err := onboard.WriteBlock(generated, path)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "icloud-mcp config: %v\n", err)
		return 1
	}
	if backup != "" {
		_, _ = fmt.Fprintf(stdout, "\nWrote %s. Backup: %s\n", written, backup)
	} else {
		_, _ = fmt.Fprintf(stdout, "\nWrote %s\n", written)
	}
	return 0
}
