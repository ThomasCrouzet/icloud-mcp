//go:build !icloudmcp_dev_adhoc_helper

package reminders

// HelperRequirement is the designated requirement of the signed helper: the
// bundle identifier and a Developer ID certificate of the project team.
const HelperRequirement = `identifier "io.github.thomascrouzet.icloud-mcp.reminders" and anchor apple generic and certificate leaf[subject.OU] = "7LJSG2GM3X"`

// DevAdhocHelper reports a development build that accepts an ad hoc signed
// helper. It is false in every build without the icloudmcp_dev_adhoc_helper
// tag, release builds included.
const DevAdhocHelper = false

// helperRequirement returns the requirement that the peer check applies.
func helperRequirement() (string, error) { return HelperRequirement, nil }
