package onboard

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// appPasswordPage is the Apple support page that creates an app-specific
// password. The executable code holds no network URL: the documentation page
// carries the full link.
const appPasswordPage = "support.apple.com/102654"

// ProbeResult is the outcome of one read-only credential probe.
type ProbeResult struct {
	// Status is "ready", "unavailable", "authentication_failed", or
	// "disabled", as the doctor reports it.
	Status string
	// Code is the stable error code, empty on success.
	Code string
}

// Ready reports whether the probe succeeded.
func (p ProbeResult) Ready() bool { return p.Status == "ready" }

// CredentialProbe checks one Apple ID and app-specific password with a
// read-only Calendar probe.
type CredentialProbe func(email, password string) ProbeResult

// Doctor runs the read-only diagnostic of one configuration and returns its
// exit status.
type Doctor func(env []Variable, secret string) int

// SetupOptions are the inputs of the guided setup. Every effect is injectable,
// so the flow runs without a terminal, a secret store, or network access.
type SetupOptions struct {
	// In reads the answers. It is the process standard input by default.
	In *os.File
	// Out and Err receive the report.
	Out io.Writer
	Err io.Writer

	// NonInteractive reads no answer: the flags supply every value, and the
	// password is the first line of In unless Password is set.
	NonInteractive bool
	// Email is the Apple ID.
	Email string
	// Password is the app-specific password. An empty value asks in
	// interactive mode and reads one line in non-interactive mode.
	Password string
	// PresetName is one preset name, or "custom".
	PresetName string
	// CustomTokens is the permission list of the custom preset.
	CustomTokens string
	// MailAddress is the confirmed iCloud Mail address. An empty value asks
	// in interactive mode for every preset that grants Mail. In
	// non-interactive mode, an empty value keeps Mail off for the read-only
	// and assistant presets, and the full and custom presets use the Apple ID.
	MailAddress string
	// AllowedRecipients is required when the token list contains mail.send.
	AllowedRecipients string
	// DefaultTimezone sets ICLOUD_MCP_DEFAULT_TZ.
	DefaultTimezone string
	// StoreName selects a secret store: auto, keychain, secret-service, file.
	StoreName string
	// StorePath overrides the password file path.
	StorePath string
	// Command is the absolute path of the server binary in the host block.
	Command string
	// HostName selects the host configuration to print. Empty skips that step.
	HostName string
	// Write writes the host configuration file when the host documents one
	// and the writer can merge its format.
	Write bool
	// Home is the home directory of the host file locations.
	Home string
	// Goos is the target platform of the generated block.
	Goos string

	// Probe, Doctor, Store, and Now are the injected dependencies.
	Probe  CredentialProbe
	Doctor Doctor
	Store  SecretStore
	Now    func() time.Time
	// SystemZone returns the IANA zone of the host, or an empty string. The
	// interactive setup offers it as the default time zone. Nil reads the
	// host sources.
	SystemZone func() string
}

// Result reports what setup did.
type Result struct {
	// Store is the store that holds the password.
	Store SecretStore
	// Preset is the selected permission preset.
	Preset Preset
	// Host is the selected host name, empty when the step was skipped.
	Host string
	// Block is the printed host configuration.
	Block string
	// Written is the host file path that setup wrote, empty when it wrote
	// none.
	Written string
	// Backup is the backup path of an existing host file.
	Backup string
	// DoctorStatus is the exit status of the diagnostic.
	DoctorStatus int
}

// Run executes the guided setup. It stores nothing before the credential probe
// succeeds.
func Run(options SetupOptions) (Result, error) {
	if options.In == nil {
		options.In = os.Stdin
	}
	if options.Out == nil {
		options.Out = os.Stdout
	}
	if options.Err == nil {
		options.Err = os.Stderr
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if options.Goos == "" {
		options.Goos = hostPlatform()
	}
	if options.Home == "" {
		options.Home, _ = os.UserHomeDir()
	}
	if options.Probe == nil {
		return Result{}, errors.New("setup needs a credential probe")
	}
	prompt := NewPrompter(options.In, options.Out)

	say(options.Out, "icloud-mcp setup\n\n")
	say(options.Out, "Create an app-specific password at %s first.\n", appPasswordPage)
	say(options.Out, "Use it here, never the main Apple ID password.\n\n")

	email := strings.TrimSpace(options.Email)
	if email == "" && options.NonInteractive {
		email = strings.TrimSpace(os.Getenv(envEmail))
	}
	if email == "" && !options.NonInteractive {
		answer, err := prompt.Default("Apple ID", email)
		if err != nil {
			return Result{}, err
		}
		email = strings.TrimSpace(answer)
	}
	if email == "" {
		return Result{}, errors.New("an Apple ID is required")
	}
	if err := validAppleID(email); err != nil {
		return Result{}, err
	}

	password := options.Password
	if password == "" {
		if options.NonInteractive {
			line, err := readPlainLine(options.In)
			if err != nil {
				return Result{}, err
			}
			password = line
		} else {
			say(options.Out, "\n")
			answer, err := prompt.Secret("App-specific password (no echo)")
			if err != nil {
				return Result{}, err
			}
			password = answer
		}
	}
	if password == "" {
		return Result{}, errors.New("an app-specific password is required")
	}

	// 1. Check the credential before anything is stored.
	probe := options.Probe(email, password)
	if !probe.Ready() {
		code := probe.Code
		if code == "" {
			code = "probe_failed"
		}
		say(options.Out, "\nCredential check failed (%s). Nothing was saved.\n", code)
		say(options.Out, "Confirm the Apple ID and create a new app-specific password at %s.\n", appPasswordPage)
		return Result{}, fmt.Errorf("credential check failed (%s)", code)
	}
	say(options.Out, "\nCredential check: ready\n")

	// 2. Choose the preset.
	preset, err := choosePreset(options, prompt)
	if err != nil {
		return Result{}, err
	}
	grantsMail := preset.Mail
	preset, mailAddress, err := chooseMailAddress(options, preset, prompt, email)
	if err != nil {
		return Result{}, err
	}
	if grantsMail && mailAddress == "" && !preset.CopiesAppleIDToMail(mailAddress) {
		say(options.Out, "No iCloud Mail address: the configuration has no Mail capability.\n")
	}
	recipients := strings.TrimSpace(options.AllowedRecipients)
	if containsToken(preset.Tokens(options.Goos, mailAddress != ""), "mail.send") && recipients == "" {
		if options.NonInteractive {
			return Result{}, errors.New("mail.send needs exact allowed recipients")
		}
		answer, err := prompt.Line("Allowed recipients for send, comma separated")
		if err != nil {
			return Result{}, err
		}
		recipients = strings.TrimSpace(answer)
		if recipients == "" {
			return Result{}, errors.New("mail.send needs exact allowed recipients")
		}
	}

	timezone, err := chooseTimezone(options, prompt)
	if err != nil {
		return Result{}, err
	}
	options.DefaultTimezone = timezone

	// 3. Select the store and check the configuration shape before saving.
	store, err := resolveStore(options)
	if err != nil {
		return Result{}, err
	}
	environment := EnvironmentOptions{
		AppleID:           email,
		MailAddress:       mailAddress,
		CredentialSource:  store.CredentialSource(),
		AllowedRecipients: recipients,
		DefaultTimezone:   options.DefaultTimezone,
		Goos:              options.Goos,
	}
	env, err := preset.Environment(environment)
	if err != nil {
		return Result{}, err
	}
	if err := ValidateEnvironment(env); err != nil {
		return Result{}, fmt.Errorf("the configuration cannot boot: %w", err)
	}
	if preset.CopiesAppleIDToMail(mailAddress) {
		say(options.Err, "%s\n", MailAddressCopyNote)
	}
	if err := ValidateSecret(env, password); err != nil {
		return Result{}, fmt.Errorf("the app-specific password is not usable: %w", err)
	}

	// 4. Store the password.
	if err := store.Save(email, password); err != nil {
		fallback, fallbackErr := NewFileStore(options.StorePath)
		if fallbackErr != nil {
			return Result{}, err
		}
		if saveErr := fallback.Save(email, password); saveErr != nil {
			return Result{}, err
		}
		say(options.Err, "warning: %v\n", err)
		say(options.Err, "warning: the password is now in %s\n", fallback.Location())
		store = fallback
		environment.CredentialSource = store.CredentialSource()
		if env, err = preset.Environment(environment); err != nil {
			return Result{}, err
		}
	}
	say(options.Out, "Password stored in %s.\n", store.Location())

	// 5. Run the diagnostic.
	result := Result{Store: store, Preset: preset}
	if options.Doctor != nil {
		say(options.Out, "\n")
		result.DoctorStatus = options.Doctor(env, password)
	}

	// 6. Offer the host configuration.
	if options.HostName == "" && !options.NonInteractive {
		names := append(HostNames(), "none")
		selected, err := prompt.Choice("\nHost configuration to print", names, len(names)-1)
		if err != nil {
			return Result{}, err
		}
		if selected < len(names)-1 {
			options.HostName = names[selected]
		}
	}
	if options.HostName == "" {
		say(options.Out, "\nRun icloud-mcp config --host <name> to print a host configuration.\n")
		return result, nil
	}
	// The preset goes in as resolved: the answer none changed it.
	generated, err := generatePreset(GenerateOptions{
		HostName:          options.HostName,
		AppleID:           email,
		MailAddress:       mailAddress,
		CredentialSource:  store.CredentialSource(),
		AllowedRecipients: recipients,
		DefaultTimezone:   options.DefaultTimezone,
		Command:           options.Command,
		Goos:              options.Goos,
	}, preset)
	if err != nil {
		return Result{}, err
	}
	result.Host = generated.Host.Name
	result.Block = generated.Block
	say(options.Out, "\nHost configuration for %s:\n\n%s", generated.Host.Title, generated.Block)
	if generated.Host.Note != "" {
		say(options.Out, "\n%s\n", generated.Host.Note)
	}

	// 7. Write the host file when the host documents one and the writer can
	// merge its format. A YAML or TOML file stays a paste, so setup prints
	// the instruction instead of a question that can only fail.
	path := generated.Host.DocumentedPath(options.Home, options.Goos)
	refusal := hostFileRefusal(generated.Host.Format)
	write := options.Write
	if !write && !options.NonInteractive && path != "" && refusal == "" {
		// A project-scope file resolves against the working directory, so the
		// question shows that directory and defaults to no.
		answer, err := prompt.Confirm("\nWrite "+displayPath(path)+" now", filepath.IsAbs(path))
		if err != nil {
			return Result{}, err
		}
		write = answer
	}
	if write && path == "" {
		return Result{}, fmt.Errorf("%s has no documented file location; paste the block", generated.Host.Title)
	}
	if !write {
		if refusal != "" && path != "" {
			say(options.Out, "\n%s %s, so setup does not write that file. Paste the block into %s, then restart %s.\n",
				generated.Host.Title, refusal, displayPath(path), generated.Host.Title)
			return result, nil
		}
		say(options.Out, "Restart %s after you paste the block.\n", generated.Host.Title)
		return result, nil
	}
	written, backup, err := writeHostBlock(generated, path, options.Now)
	if err != nil {
		return Result{}, err
	}
	result.Written, result.Backup = written, backup
	if backup != "" {
		say(options.Out, "Wrote %s. Backup: %s\n", written, backup)
	} else {
		say(options.Out, "Wrote %s\n", written)
	}
	say(options.Out, "Restart %s to load the server.\n", generated.Host.Title)
	return result, nil
}

// choosePreset returns the preset of the request, asking when it is unset.
func choosePreset(options SetupOptions, prompt *Prompter) (Preset, error) {
	if options.PresetName != "" {
		return resolvePreset(options.PresetName, options.CustomTokens)
	}
	if options.NonInteractive {
		return resolvePreset("", "")
	}
	presets := Presets()
	labels := make([]string, 0, len(presets)+1)
	for _, preset := range presets {
		labels = append(labels, preset.Name+": "+preset.Summary)
	}
	labels = append(labels, CustomPresetName+": the exact capability tokens you name")
	selected, err := prompt.Choice("\nCapability preset", labels, 0)
	if err != nil {
		return Preset{}, err
	}
	if selected == len(labels)-1 {
		answer, err := prompt.Line("Capability tokens, comma separated")
		if err != nil {
			return Preset{}, err
		}
		return CustomPreset(strings.Split(answer, ","))
	}
	return presets[selected], nil
}

// noMailAnswer is the answer that keeps Mail out of a preset that asks for the
// Mail address.
const noMailAnswer = "none"

// chooseMailAddress returns the preset and the confirmed iCloud Mail address.
// In interactive mode, every preset that grants Mail asks the question, with
// the Apple ID as the default answer. The answer "none" removes the Mail
// tokens and the Mail gate from the preset. A flag value, the non-interactive
// mode, and a preset without Mail ask nothing and keep the preset.
func chooseMailAddress(options SetupOptions, preset Preset, prompt *Prompter, email string) (Preset, string, error) {
	address := strings.TrimSpace(options.MailAddress)
	if !preset.Mail || address != "" || options.NonInteractive {
		return preset, address, nil
	}
	answer, err := prompt.Default("iCloud Mail address, or "+noMailAnswer+" for no Mail", email)
	if err != nil {
		return Preset{}, "", err
	}
	if strings.EqualFold(strings.TrimSpace(answer), noMailAnswer) {
		withoutMail, err := preset.WithoutMail()
		return withoutMail, "", err
	}
	return preset, strings.TrimSpace(answer), nil
}

// chooseTimezone returns the ICLOUD_MCP_DEFAULT_TZ value. The flag wins. In
// interactive mode, setup offers the zone of the host as the default answer
// and asks again after an answer that is not an IANA zone name. A host
// without a readable zone, and the non-interactive mode, ask nothing.
func chooseTimezone(options SetupOptions, prompt *Prompter) (string, error) {
	timezone := strings.TrimSpace(options.DefaultTimezone)
	if timezone != "" || options.NonInteractive {
		return timezone, nil
	}
	systemZone := options.SystemZone
	if systemZone == nil {
		systemZone = func() string { return DetectZone(SystemZoneSources()) }
	}
	detected := systemZone()
	if detected == "" {
		return "", nil
	}
	for {
		answer, err := prompt.Default("Time zone", detected)
		if err != nil {
			return "", err
		}
		if answer = strings.TrimSpace(answer); validZone(answer) {
			return answer, nil
		}
		say(options.Out, "Use an IANA time zone name, such as Europe/Paris.\n")
	}
}

// resolveStore returns the store of the request.
func resolveStore(options SetupOptions) (SecretStore, error) {
	if options.Store != nil {
		return options.Store, nil
	}
	name := options.StoreName
	if name == "" {
		name = CredentialStoreAuto
	}
	return StoreByName(name, options.StorePath)
}

// displayPath returns the host file path as the operator sees it: an absolute
// path unchanged, and a project-relative path resolved against the working
// directory.
func displayPath(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	if resolved, err := filepath.Abs(path); err == nil {
		return resolved
	}
	return path
}

// validAppleID checks one identity with the server configuration loader.
func validAppleID(email string) error {
	values := map[string]string{
		envEmail:              email,
		envReadOnly:           "true",
		envPermissions:        "calendar.read",
		envValidationPassword: validationSecret,
	}
	if err := validateValues(values); err != nil {
		return fmt.Errorf("the Apple ID is not a valid address")
	}
	return nil
}

// readPlainLine reads one line without terminal echo control.
func readPlainLine(in *os.File) (string, error) {
	if in == nil {
		return "", errNoInput
	}
	prompt := NewPrompter(in, nil)
	line, err := prompt.line()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// say writes a report line. A failed write changes no outcome.
func say(out io.Writer, format string, args ...any) {
	if out == nil {
		return
	}
	_, _ = fmt.Fprintf(out, format, args...)
}
