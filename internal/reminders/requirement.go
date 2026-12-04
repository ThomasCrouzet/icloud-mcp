//go:build !icloudmcp_dev_adhoc_helper

package reminders

// HelperRequirement is the designated requirement of the signed helper: the
// bundle identifier and a Developer ID certificate of the project team. The
// two field checks require the Developer ID intermediate CA and the
// Developer ID Application leaf, so a certificate of another kind (for
// example Apple Development) of the same team does not meet it.
const HelperRequirement = `identifier "io.github.thomascrouzet.icloud-mcp.reminders" and anchor apple generic and certificate leaf[subject.OU] = "7LJSG2GM3X" and certificate 1[field.1.2.840.113635.100.6.2.6] exists and certificate leaf[field.1.2.840.113635.100.6.1.13] exists`

// DevAdhocHelper reports a development build that accepts an ad hoc signed
// helper. It is false in every build without the icloudmcp_dev_adhoc_helper
// tag, release builds included.
const DevAdhocHelper = false
