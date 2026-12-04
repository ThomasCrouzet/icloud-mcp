//go:build icloudmcp_dev_adhoc_helper

package reminders

import "os"

// DevHelperCDHashEnv pins the ad hoc signed helper of a development build.
// The value is the 40 lower-case hex characters of the CDHash line of
// `codesign -dvvv IcloudMcpReminders.app`. Only a build with the development
// tag reads it; a release build has no code for it. It is an environment
// variable and not a link flag: the development helper pins the client
// cdhash in its signed Info.plist, so a helper pin inside the client binary
// would make the two hashes depend on each other.
const DevHelperCDHashEnv = "ICLOUD_MCP_DEV_HELPER_CDHASH"

// HelperIdentifier is the bundle identifier part of the requirement.
const HelperIdentifier = `identifier "io.github.thomascrouzet.icloud-mcp.reminders"`

// DevAdhocHelper reports a development build that accepts an ad hoc signed
// helper with the pinned code directory hash. A binary built with this tag
// must never ship. Build it only to test a helper from
// scripts/build-reminders-helper.sh.
const DevAdhocHelper = true

// ReasonDevHelperNotPinned is the reason when a development build has no
// valid helper cdhash.
const ReasonDevHelperNotPinned = "dev_helper_not_pinned"

// helperRequirement returns the bundle identifier and the pinned cdhash.
// Without a valid pin, the development build starts no helper.
func helperRequirement() (string, error) {
	return devRequirement(os.Getenv(DevHelperCDHashEnv))
}

func devRequirement(cdhash string) (string, error) {
	if !validCDHash(cdhash) {
		return "", &Error{
			Code: CodeUnavailable, Reason: ReasonDevHelperNotPinned,
			Message: "development build has no valid helper cdhash; set " + DevHelperCDHashEnv + " to 40 lower-case hex characters",
		}
	}
	return HelperIdentifier + ` and cdhash H"` + cdhash + `"`, nil
}

func validCDHash(value string) bool {
	if len(value) != 40 {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
