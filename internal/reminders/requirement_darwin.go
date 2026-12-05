//go:build darwin && !icloudmcp_dev_adhoc_helper

package reminders

// helperRequirement returns the requirement that the launcher and the peer
// check apply.
func helperRequirement() (string, error) { return HelperRequirement, nil }
