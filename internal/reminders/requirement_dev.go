//go:build icloudmcp_dev_adhoc_helper

package reminders

// HelperRequirement, in a development build only, checks the bundle
// identifier and not the certificate. Any local signer can meet it, so a
// binary built with this tag must never ship. Build it only to test an ad
// hoc signed helper from scripts/build-reminders-helper.sh.
const HelperRequirement = `identifier "io.github.thomascrouzet.icloud-mcp.reminders"`

// DevAdhocHelper reports a development build that accepts an ad hoc signed
// helper.
const DevAdhocHelper = true
