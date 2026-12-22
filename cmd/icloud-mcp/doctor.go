package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
	"github.com/ThomasCrouzet/icloud-mcp/internal/machelper"
	maildomain "github.com/ThomasCrouzet/icloud-mcp/internal/mail"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mail/imapadapter"
	"github.com/ThomasCrouzet/icloud-mcp/internal/maps"
	"github.com/ThomasCrouzet/icloud-mcp/internal/music"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
	"github.com/ThomasCrouzet/icloud-mcp/internal/watch"
)

// doctorProbeTimeout bounds one network probe of a diagnostic run.
const doctorProbeTimeout = 10 * time.Second

type doctorDomain struct {
	Domain         string   `json:"domain"`
	Status         string   `json:"status"`
	CheckedAt      string   `json:"checkedAt,omitempty"`
	ErrorCode      string   `json:"errorCode,omitempty"`
	Stage          string   `json:"stage,omitempty"`
	Reason         string   `json:"reason,omitempty"`
	Mailboxes      int      `json:"mailboxes,omitempty"`
	CondStore      bool     `json:"condStore,omitempty"`
	Move           bool     `json:"move,omitempty"`
	UIDPlus        bool     `json:"uidPlus,omitempty"`
	SpecialUse     bool     `json:"specialUse,omitempty"`
	AddressBooks   int      `json:"addressBooks,omitempty"`
	SupportedVCard []string `json:"supportedVCard,omitempty"`
	// HelperVersion, MacOSVersion, and Authorization come from the read-only
	// status exchange with the local signed helper. They are set only on the
	// Reminders, iCloud Drive, Photos, Maps, and Apple Music entries.
	HelperVersion string `json:"helperVersion,omitempty"`
	MacOSVersion  string `json:"macOSVersion,omitempty"`
	Authorization string `json:"authorization,omitempty"`
	// WatchLimits states the change-notification bounds in force. It is set
	// only on the watcher entry, which makes no network request.
	WatchLimits string `json:"watchLimits,omitempty"`
}

type doctorReport struct {
	Version      string          `json:"version"`
	ReadOnly     bool            `json:"readOnly"`
	Capabilities map[string]bool `json:"capabilities"`
	Domains      []doctorDomain  `json:"domains"`
}

func runDoctor(cfg *config.Config, format string, stdout io.Writer) int {
	return runDoctorWithProbe(cfg, format, stdout, doctorProbe)
}

func runDoctorWithProbe(cfg *config.Config, format string, stdout io.Writer, probe func(*config.Config, string) doctorDomain) int {
	// The helper probe gets the bound of the helper status command: the first
	// launch of a quarantined helper copy can exceed the network probe bound,
	// inside the LaunchServices open step and after it. The MCP server path
	// keeps its own timeouts.
	return runDoctorReport(cfg, format, stdout, probe, helperStatusTimeout, true)
}

// runDoctorReport builds and prints the report. helperTimeout bounds one helper
// status exchange, and a zero value selects doctorProbeTimeout, which setup
// keeps because it runs before the helper is installed. helperStatus makes an
// enabled helper domain that is not ready a failure of the run. Setup passes
// false, because it writes the profile before the signed helper is installed
// and authorized, and still prints the helper lines.
func runDoctorReport(cfg *config.Config, format string, stdout io.Writer, probe func(*config.Config, string) doctorDomain, helperTimeout time.Duration, helperStatus bool) int {
	if format != "text" && format != "json" {
		_, _ = fmt.Fprintln(stdout, "doctor: format must be text or json")
		return 2
	}
	if helperTimeout <= 0 {
		helperTimeout = doctorProbeTimeout
	}
	report := doctorReport{
		Version: version, ReadOnly: cfg.ReadOnly,
		Capabilities: configuredCapabilities(cfg),
	}
	status := 0
	for _, name := range []string{"calendar", "contacts", "mail"} {
		domain := probe(cfg, name)
		if domain.Status != "disabled" && domain.Status != "ready" {
			status = 1
		}
		report.Domains = append(report.Domains, domain)
	}
	for _, domain := range doctorHelperDomains(cfg, helperTimeout) {
		if helperStatus && domain.Status != "disabled" && domain.Status != "ready" {
			status = 1
		}
		report.Domains = append(report.Domains, domain)
	}
	report.Domains = append(report.Domains, doctorWatchDomain(cfg))
	if format == "json" {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return 2
		}
	} else {
		_, _ = fmt.Fprintf(stdout, "version: %s\nread_only: %t\n", report.Version, report.ReadOnly)
		for _, domain := range report.Domains {
			line := fmt.Sprintf("%s: %s", domain.Domain, domain.Status)
			if domain.ErrorCode != "" && domain.ErrorCode != domain.Status {
				line += " (" + domain.ErrorCode + ")"
			}
			if domain.Stage != "" && domain.Reason != "" {
				line += " stage=" + domain.Stage + " reason=" + domain.Reason
			} else if domain.Reason != "" {
				line += " reason=" + domain.Reason
			}
			if domain.HelperVersion != "" {
				line += " helper_version=" + domain.HelperVersion
			}
			if domain.MacOSVersion != "" {
				line += " macos_version=" + domain.MacOSVersion
			}
			if domain.Authorization != "" {
				line += " authorization=" + domain.Authorization
			}
			if domain.Mailboxes > 0 {
				line += fmt.Sprintf(" mailboxes=%d condstore=%t move=%t uidplus=%t special_use=%t", domain.Mailboxes, domain.CondStore, domain.Move, domain.UIDPlus, domain.SpecialUse)
			}
			if domain.AddressBooks > 0 {
				line += fmt.Sprintf(" address_books=%d", domain.AddressBooks)
			}
			if domain.WatchLimits != "" {
				line += " " + domain.WatchLimits
			}
			_, _ = fmt.Fprintln(stdout, line)
		}
		if doctorHasNotDarwinDomain(report.Domains) {
			_, _ = fmt.Fprintln(stdout, doctorNotDarwinAdvice)
		}
	}
	return status
}

// doctorNotDarwinAdvice tells the operator what to do when an enabled
// macOS-only domain cannot run in this build. The run keeps exit status 1
// until the configuration stops enabling it.
const doctorNotDarwinAdvice = "doctor: this build cannot run the macOS helper app, so the enabled macOS-only domains stay unavailable.\n" +
	"Disable Reminders, iCloud Drive, Photos, Maps and Apple Music, or use a setup preset that leaves them out:\n" +
	"unset ICLOUD_MCP_ENABLE_REMINDERS, ICLOUD_MCP_ENABLE_DRIVE, ICLOUD_MCP_ENABLE_PHOTOS, ICLOUD_MCP_ENABLE_MAPS and ICLOUD_MCP_ENABLE_MUSIC."

// doctorHasNotDarwinDomain reports whether one helper domain failed only
// because this build is not for macOS.
func doctorHasNotDarwinDomain(domains []doctorDomain) bool {
	for _, domain := range domains {
		if domain.Reason == helperclient.ReasonNotDarwin {
			return true
		}
	}
	return false
}

// doctorWatchDomain reports the change-notification configuration. It reads no
// account data and makes no network request: the watcher starts its first
// connection only when a client subscribes.
func doctorWatchDomain(cfg *config.Config) doctorDomain {
	if cfg == nil || !cfg.EnableWatcher {
		return doctorDomain{Domain: "watcher", Status: "disabled"}
	}
	return doctorDomain{
		Domain:    "watcher",
		Status:    "ready",
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
		WatchLimits: fmt.Sprintf("max_subscriptions=%d calendar_poll_s=%d mail_idle_refresh_s=%d",
			watch.MaxSubscriptions,
			int(watch.DefaultCalendarInterval/time.Second),
			int(imapadapter.DefaultIdleRefresh/time.Second)),
	}
}

// configuredCapabilities reports every capability token that the configuration
// accepts, so the report never hides a granted effect.
// doctorHelperDomainProbe reports one helper domain from local checks only.
// Tests replace it.
var doctorHelperDomainProbe = doctorHelperDomain

// doctorHelperDomains reports the helper domains this build serves. A domain
// that the configuration does not enable reports disabled and is never probed,
// so doctor makes no local helper call the operator did not configure.
func doctorHelperDomains(cfg *config.Config, helperTimeout time.Duration) []doctorDomain {
	set := cfg.Capabilities()
	domains := helperDomains()
	report := make([]doctorDomain, 0, len(domains))
	for _, domain := range domains {
		enabled := false
		switch domain.name {
		case machelper.DomainReminders:
			enabled = set.RemindersRead || set.RemindersWrite || set.RemindersDelete ||
				set.RemindersLists || set.RemindersListsDelete
		case driveDomain:
			enabled = set.DriveRead || set.DriveWrite || set.DriveDelete
		case photosDomain:
			enabled = set.PhotosRead || set.PhotosWrite
		case mapsDomain:
			enabled = set.MapsRead
		case musicDomain:
			enabled = set.MusicRead || set.MusicWrite
		}
		if !enabled {
			report = append(report, doctorDomain{Domain: domain.name, Status: "disabled"})
			continue
		}
		report = append(report, doctorHelperDomainProbe(cfg, domain, helperTimeout))
	}
	return report
}

// doctorHelperDomain checks one enabled helper domain, within helperTimeout.
// The status exchange launches the signed helper and reads its state, so it
// proves that the app is present, that its signature is accepted, and that the
// privacy grant exists. The launch gets the same bound for the LaunchServices
// open step and for the socket wait. It changes nothing.
func doctorHelperDomain(_ *config.Config, domain helperDomain, helperTimeout time.Duration) doctorDomain {
	entry := doctorDomain{Domain: domain.name, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	if !domain.supported() {
		entry.Status = "unavailable"
		entry.ErrorCode = "unavailable"
		entry.Reason = helperclient.ReasonNotDarwin
		return entry
	}
	ctx, cancel := context.WithTimeout(context.Background(), helperTimeout)
	defer cancel()
	client := domain.newClient(helperTimeout)
	if closer, ok := client.(interface{ Close() }); ok {
		defer closer.Close()
	}
	status, err := client.Status(ctx)
	if err != nil {
		entry.Status = "unavailable"
		entry.ErrorCode = "unavailable"
		if typed := reminders.AsError(err); typed != nil {
			entry.ErrorCode = string(typed.Code)
			entry.Reason = typed.Reason
		}
		return entry
	}
	entry.HelperVersion = status.HelperVersion
	entry.MacOSVersion = status.MacOSVersion
	entry.Authorization = status.Authorization
	if !doctorHelperAuthorized(domain.name, status.Authorization) {
		entry.Status = "authorization_required"
		entry.ErrorCode = "authorization"
		return entry
	}
	entry.Status = "ready"
	return entry
}

// doctorHelperAuthorized reports whether one status grants the access the domain
// needs. Photos also works with a limited library for reads.
func doctorHelperAuthorized(name, authorization string) bool {
	if authorization == reminders.AuthorizationFullAccess {
		return true
	}
	if name == mapsDomain {
		return authorization == maps.AuthorizationNotRequired
	}
	if name == musicDomain {
		return authorization == music.AuthorizationAuthorized
	}
	return name == photosDomain && authorization == photos.AuthorizationLimited
}

func configuredCapabilities(cfg *config.Config) map[string]bool {
	set := cfg.Capabilities()
	return map[string]bool{
		"calendarRead": set.CalendarRead, "calendarWrite": set.CalendarWrite, "calendarDelete": set.CalendarDelete,
		"calendarSchedule":    cfg.EffectivePermissions().ExplicitCalendarSchedule(),
		"calendarCollections": set.CalendarCollections, "calendarCollectionsDelete": set.CalendarCollectionsDelete,
		"contactsRead": set.ContactsRead, "contactsWrite": set.ContactsWrite, "contactsDelete": set.ContactsDelete,
		"mailRead": set.MailRead, "mailMutate": set.MailMutate, "mailTrash": set.MailTrash, "mailSend": set.MailSend,
		"mailArchive": set.MailArchive, "mailAttachmentsRead": set.MailAttachmentsRead,
		"mailAttachmentsSend": set.MailAttachmentsSend, "mailDrafts": set.MailDrafts,
		"mailMailboxesWrite": set.MailMailboxesWrite, "mailMailboxesDelete": set.MailMailboxesDelete,
		"remindersRead": set.RemindersRead, "remindersWrite": set.RemindersWrite, "remindersDelete": set.RemindersDelete,
		"remindersLists": set.RemindersLists, "remindersListsDelete": set.RemindersListsDelete,
		"driveRead": set.DriveRead, "driveWrite": set.DriveWrite, "driveDelete": set.DriveDelete,
		"photosRead": set.PhotosRead, "photosWrite": set.PhotosWrite,
		"mapsRead":  set.MapsRead,
		"musicRead": set.MusicRead, "musicWrite": set.MusicWrite,
	}
}

func doctorProbe(cfg *config.Config, name string) doctorDomain {
	return doctorProbeWithServices(cfg, name, newOptionalServices)
}

func doctorProbeWithServices(cfg *config.Config, name string, optionalServices func(*config.Config) (contacts.Service, maildomain.Service, error)) doctorDomain {
	set := cfg.Capabilities()
	enabled := false
	switch name {
	case "calendar":
		enabled = set.CalendarRead || set.CalendarWrite || set.CalendarDelete
	case "contacts":
		enabled = set.ContactsRead || set.ContactsWrite || set.ContactsDelete
	case "mail":
		enabled = set.MailRead || set.MailMutate || set.MailTrash || set.MailSend
	}
	if !enabled {
		return doctorDomain{Domain: name, Status: "disabled"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), doctorProbeTimeout)
	defer cancel()
	domain := doctorDomain{Domain: name, CheckedAt: time.Now().UTC().Format(time.RFC3339)}
	var err error
	switch name {
	case "calendar":
		_, err = newCalendarClient(cfg).ListCalendars(ctx)
	case "contacts":
		contactsService, _, serviceErr := optionalServices(cfg)
		if serviceErr != nil {
			err = serviceErr
		} else if contactsService == nil {
			err = fmt.Errorf("contacts client is missing")
		} else {
			var books []contacts.AddressBook
			books, err = contactsService.ListAddressBooks(ctx)
			domain.AddressBooks = len(books)
			for _, book := range books {
				domain.SupportedVCard = append(domain.SupportedVCard, book.SupportedVersions...)
			}
		}
	case "mail":
		_, mailService, serviceErr := optionalServices(cfg)
		if serviceErr != nil {
			err = serviceErr
		} else if mailService == nil {
			err = fmt.Errorf("mail client is missing")
		} else if probe, ok := mailService.(interface {
			Probe(context.Context) (maildomain.ProbeResult, error)
		}); ok {
			var result maildomain.ProbeResult
			result, err = probe.Probe(ctx)
			domain.Mailboxes = result.Mailboxes
			domain.CondStore = result.CondStore
			domain.Move = result.Move
			domain.UIDPlus = result.UIDPlus
			domain.SpecialUse = result.SpecialUse
		} else {
			err = fmt.Errorf("mail probe is unavailable")
		}
	}
	if err == nil {
		domain.Status = "ready"
		return domain
	}
	domain.Status = "unavailable"
	if icloudError := icloud.AsICloudError(err); icloudError != nil {
		if icloudError.Code == icloud.CodeAuthentication || icloudError.Code == icloud.CodeAuthenticationRefused || icloudError.Code == icloud.CodeAuthorization {
			domain.Status = "authentication_failed"
		}
		domain.ErrorCode = string(icloudError.Code)
	}
	if contactsError := contacts.AsError(err); contactsError != nil {
		if contactsError.Code == contacts.CodeAuthentication || contactsError.Code == contacts.CodeAuthorization {
			domain.Status = "authentication_failed"
		}
		domain.ErrorCode = string(contactsError.Code)
	}
	if mailError := maildomain.AsError(err); mailError != nil {
		if mailError.Code == maildomain.CodeAuthentication || mailError.Code == maildomain.CodeAuthorization {
			domain.Status = "authentication_failed"
		}
		domain.ErrorCode = string(mailError.Code)
		domain.Stage, domain.Reason = mailError.Diagnostic()
	}
	if domain.ErrorCode == "" {
		domain.ErrorCode = "probe_failed"
	}
	return domain
}
