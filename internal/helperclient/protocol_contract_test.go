package helperclient_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/ThomasCrouzet/icloud-mcp/internal/drive"
	"github.com/ThomasCrouzet/icloud-mcp/internal/helperclient"
	"github.com/ThomasCrouzet/icloud-mcp/internal/photos"
	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

// swiftConstant returns the byte count of one Swift constant, for example
// `public static let maxRequestBytes = 2 * 1024 * 1024`. The constant must
// name a product of integer literals. A missing file, a renamed constant, or
// an expression this reader cannot evaluate fails the test: a pin that skips
// itself is worse than no pin.
func swiftConstant(t *testing.T, path, name string) int {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	pattern := regexp.MustCompile(`(?m)^[ \t]*public static let ` + regexp.QuoteMeta(name) + `[ \t]*=[ \t]*([0-9_ \t*]+)$`)
	match := pattern.FindSubmatch(source)
	if match == nil {
		t.Fatalf("%s declares no public static let %s; the Go pin needs the constant", path, name)
	}
	value := 1
	for _, factor := range strings.Split(string(match[1]), "*") {
		number, err := strconv.Atoi(strings.ReplaceAll(strings.TrimSpace(factor), "_", ""))
		if err != nil {
			t.Fatalf("%s %s is not a product of integer literals: %q", path, name, match[1])
		}
		value *= number
	}
	return value
}

// TestEveryClientSpeaksTheHelperProtocolVersion keeps the Go clients and the
// Swift helper on one protocol version. One helper app serves every domain,
// so a client that lags behind fails with helper_version_mismatch on a real
// Mac while its own unit tests still pass.
func TestEveryClientSpeaksTheHelperProtocolVersion(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/HelperCore/Envelope.swift")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`public static let version = (\d+)`).FindSubmatch(source)
	if match == nil {
		t.Fatal("Envelope.swift declares no helper protocol version")
	}
	helper, err := strconv.Atoi(string(match[1]))
	if err != nil {
		t.Fatal(err)
	}
	if helperclient.ProtocolVersion != helper {
		t.Errorf("helperclient speaks version %d, the helper serves %d", helperclient.ProtocolVersion, helper)
	}
	if reminders.ProtocolVersion != helper {
		t.Errorf("the Reminders client speaks version %d, the helper serves %d", reminders.ProtocolVersion, helper)
	}
}

// TestTheRequestFrameMatchesTheHelper keeps the request frame of the Go client
// equal to the frame of the Swift helper. Each side holds its own worst case,
// so a client frame raised above the helper frame passes every client test and
// then loses the request at the helper: a 256 KiB write arrives as a refused
// frame after the client already accepted it.
func TestTheRequestFrameMatchesTheHelper(t *testing.T) {
	helper := swiftConstant(t, "../../helper/macos/Sources/HelperCore/Limits.swift", "maxRequestBytes")
	if helperclient.MaxRequestBytes != helper {
		t.Errorf("helperclient.MaxRequestBytes is %d, the helper reads %d; one side changed alone", helperclient.MaxRequestBytes, helper)
	}
}

// TestTheReplyFrameMatchesTheHelper keeps the reply frame of the Go side equal
// to the reply frame of the Swift helper, for the same reason in the other
// direction: a reply the helper writes is a reply the client must read.
func TestTheReplyFrameMatchesTheHelper(t *testing.T) {
	helper := swiftConstant(t, "../../helper/macos/Sources/HelperCore/Limits.swift", "maxResponseBytes")
	if helperclient.MaxResponseBytes != helper {
		t.Errorf("helperclient.MaxResponseBytes is %d, the helper writes %d; one side changed alone", helperclient.MaxResponseBytes, helper)
	}
}

// TestTheDriveWriteBoundMatchesTheHelper keeps the Drive write limit of the Go
// client equal to the write limit of the Swift router. The client and the
// helper both refuse a longer text, so a client limit above the helper limit
// sends a write that the helper refuses, and a client limit below it refuses a
// write that the helper would have accepted.
func TestTheDriveWriteBoundMatchesTheHelper(t *testing.T) {
	helper := swiftConstant(t, "../../helper/macos/Sources/DriveDomain/Router.swift", "maxWriteBytes")
	if drive.MaxWriteBytes != helper {
		t.Errorf("drive.MaxWriteBytes is %d, the helper stores %d; one side changed alone", drive.MaxWriteBytes, helper)
	}
}

// swiftReasons returns the values of the ErrorReason constants of the Swift
// helper, for example "stale" for `public static let stale = "stale"`.
func swiftReasons(t *testing.T) map[string]bool {
	t.Helper()
	source, err := os.ReadFile("../../helper/macos/Sources/HelperCore/Errors.swift")
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]bool{}
	pattern := regexp.MustCompile(`(?m)^[ \t]*public static let [A-Za-z]+ = "([a-z0-9_]+)"$`)
	for _, match := range pattern.FindAllSubmatch(source, -1) {
		reasons[string(match[1])] = true
	}
	if len(reasons) == 0 {
		t.Fatal("Errors.swift declares no reason; the Go pin needs the ErrorReason constants")
	}
	return reasons
}

// TestTheFrameworkFailureReasonsMatchTheHelper keeps the reason of a failed
// framework call equal on both sides. Each domain names its own framework: a
// host that reads the reason of a Photos or Drive failure must not read
// EventKit.
func TestTheFrameworkFailureReasonsMatchTheHelper(t *testing.T) {
	reasons := swiftReasons(t)
	for name, value := range map[string]string{
		"reminders.ReasonEventKitError":    reminders.ReasonEventKitError,
		"photos.ReasonPhotoKitError":       photos.ReasonPhotoKitError,
		"photos.ReasonSharedAlbumReadOnly": photos.ReasonSharedAlbumReadOnly,
		"drive.ReasonFileError":            drive.ReasonFileError,
	} {
		if !reasons[value] {
			t.Errorf("%s is %q, but the helper declares no such reason; one side changed alone", name, value)
		}
	}
	if photos.ReasonPhotoKitError == reminders.ReasonEventKitError || drive.ReasonFileError == reminders.ReasonEventKitError {
		t.Error("a Photos or Drive failure must not use the EventKit reason")
	}
}

// TestPhotosAndDriveNeverReportTheEventKitReason reads the Photos and Drive
// helper sources. internalFailure without a reason reports eventkit_error, so
// every call there must name its reason.
func TestPhotosAndDriveNeverReportTheEventKitReason(t *testing.T) {
	call := regexp.MustCompile(`internalFailure\([^)]*\)`)
	for _, dir := range []string{"PhotosDomain", "DriveDomain"} {
		files, err := filepath.Glob(filepath.Join("../../helper/macos/Sources", dir, "*.swift"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no Swift source in %s: %v", dir, err)
		}
		for _, file := range files {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			text := string(source)
			if strings.Contains(text, "eventKitError") || strings.Contains(text, "eventkit_error") {
				t.Errorf("%s names the EventKit reason", file)
			}
			for _, match := range call.FindAllString(text, -1) {
				if !strings.Contains(match, "reason:") {
					t.Errorf("%s calls %s without a reason, which reports eventkit_error", file, match)
				}
			}
		}
	}
}

// TestTheAlbumKindsMatchTheHelper keeps the album kinds of the Go client equal
// to the cases of PhotoAlbum.Kind in the Swift helper. A kind that only one side
// knows reaches the host as a result that the other side refuses.
func TestTheAlbumKindsMatchTheHelper(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/PhotosDomain/Models.swift")
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)public enum Kind: String[^{]*\{(.*?)\n    \}`).FindSubmatch(source)
	if block == nil {
		t.Fatal("Models.swift declares no PhotoAlbum.Kind enum; the Go pin needs it")
	}
	swift := map[string]bool{}
	// A case without a raw value is spelled like its name.
	for _, match := range regexp.MustCompile(`case ([A-Za-z]+)(?: = "([a-z_]+)")?`).FindAllSubmatch(block[1], -1) {
		value := string(match[2])
		if value == "" {
			value = string(match[1])
		}
		swift[value] = true
	}
	if len(swift) == 0 {
		t.Fatal("PhotoAlbum.Kind declares no case")
	}
	for _, kind := range photos.AlbumKinds {
		if !swift[kind] {
			t.Errorf("Go kind %q is not a PhotoAlbum.Kind case of the helper", kind)
		}
		delete(swift, kind)
	}
	for kind := range swift {
		t.Errorf("the helper kind %q is missing from photos.AlbumKinds", kind)
	}
}

// TestTheOlderHelperReasonIsAClientReasonAndDocumented keeps the reason of the
// older-helper refusal on the client side only. The Swift helper never sends
// it, and an older helper cannot. Both pages that list reasons name it, so a
// host that branches on it finds the case.
func TestTheOlderHelperReasonIsAClientReasonAndDocumented(t *testing.T) {
	if photos.ReasonFilterUnsupported != "helper_filter_unsupported" {
		t.Fatalf("photos.ReasonFilterUnsupported = %q", photos.ReasonFilterUnsupported)
	}
	if photos.ReasonFilterUnsupported == photos.ReasonHelperVersionMismatch {
		t.Fatal("the filter case must not reuse the protocol version reason")
	}
	if swiftReasons(t)[photos.ReasonFilterUnsupported] {
		t.Errorf("the helper declares %q, but only the client may send it", photos.ReasonFilterUnsupported)
	}
	for _, page := range []string{"../../docs/error-codes.md", "../../docs/macos-helper.md"} {
		text, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(text), "`"+photos.ReasonFilterUnsupported+"`") {
			t.Errorf("%s does not name the reason %s", page, photos.ReasonFilterUnsupported)
		}
	}
}

// TestTheVersionReasonsMatchTheHelper keeps the reasons of the file version
// tools equal on both sides. A restore refuses a conflict version with its own
// reason, so a client that renames it alone breaks the documented contract.
func TestTheVersionReasonsMatchTheHelper(t *testing.T) {
	reasons := swiftReasons(t)
	for name, value := range map[string]string{
		"drive.ReasonVersionNotFound":   drive.ReasonVersionNotFound,
		"drive.ReasonVersionNotForItem": drive.ReasonVersionNotForItem,
		"drive.ReasonVersionIsCurrent":  drive.ReasonVersionIsCurrent,
		"drive.ReasonVersionIsConflict": drive.ReasonVersionIsConflict,
	} {
		if !reasons[value] {
			t.Errorf("%s is %q, but the helper declares no such reason; one side changed alone", name, value)
		}
	}
}

// TestRestoreLimitsMatchTheHelper keeps the restore deadlines of the Go client
// equal to the values of the Swift helper. The upload wait and the helper work
// budget sit inside the connector exchange: a side that changes alone lets an
// outer layer end the call while an inner one still waits.
func TestRestoreLimitsMatchTheHelper(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/HelperCore/Limits.swift")
	if err != nil {
		t.Fatal(err)
	}
	seconds := func(name string) int {
		pattern := regexp.MustCompile(`(?m)^[ \t]*public static let ` + name + `: TimeInterval = ([0-9]+)$`)
		match := pattern.FindSubmatch(source)
		if match == nil {
			t.Fatalf("Limits.swift declares no TimeInterval %s", name)
		}
		value, err := strconv.Atoi(string(match[1]))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if got, want := seconds("restoreUploadWaitSeconds"), int(drive.RestoreUploadWait.Seconds()); got != want {
		t.Errorf("the helper waits %d s for an upload, drive.RestoreUploadWait is %d s", got, want)
	}
	if got, want := seconds("restoreWorkBudgetSeconds"), int(drive.RestoreHelperBudget.Seconds()); got != want {
		t.Errorf("the helper work budget is %d s, drive.RestoreHelperBudget is %d s", got, want)
	}
}

// TestTheRateLimitContractMatchesTheHelper keeps the rate limit code, the
// reason, and the retry delay field equal on both sides. One side that renames
// a value alone turns a throttle into an unknown internal error.
func TestTheRateLimitContractMatchesTheHelper(t *testing.T) {
	source, err := os.ReadFile("../../helper/macos/Sources/HelperCore/Errors.swift")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	if !strings.Contains(text, `case rateLimited = "`+string(helperclient.CodeRateLimited)+`"`) {
		t.Errorf("Errors.swift declares no ErrorCode %q", helperclient.CodeRateLimited)
	}
	if !swiftReasons(t)[helperclient.ReasonAppleRateLimit] {
		t.Errorf("Errors.swift declares no reason %q", helperclient.ReasonAppleRateLimit)
	}
	if !strings.Contains(text, `object["retry_after_seconds"]`) {
		t.Error("HelperError.json does not write retry_after_seconds")
	}
	retry := swiftConstant(t, "../../helper/macos/Sources/MapsDomain/MapsLimits.swift", "retryAfterSeconds")
	if retry != helperclient.RateLimitRetrySeconds {
		t.Errorf("the helper retry delay is %d s, the client documents %d s", retry, helperclient.RateLimitRetrySeconds)
	}
	for _, reason := range []string{helperclient.ReasonNoResult, helperclient.ReasonNoDirection, helperclient.ReasonUpstream} {
		if !swiftReasons(t)[reason] {
			t.Errorf("Errors.swift declares no reason %q", reason)
		}
	}
}
