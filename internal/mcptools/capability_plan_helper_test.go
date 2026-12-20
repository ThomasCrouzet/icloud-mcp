package mcptools

import (
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
)

// NewCapabilityPlan builds a test plan from the five switches that older tests
// use. It maps them to explicit permission tokens and calls
// NewCapabilityPlanFromConfig, so every test runs on a plan that production can
// build. Calendar read is always on. Without read-only, Calendar write and
// delete are on, Contacts write and delete follow contactsEnabled, and Mail
// mutate, trash, and send follow their switches.
func NewCapabilityPlan(readOnly, contactsEnabled, mailEnabled, mailMutations, mailSend bool) CapabilityPlan {
	writes := !readOnly
	return NewCapabilityPlanFromConfig(readOnly, config.CapabilitySet{
		CalendarRead:   true,
		CalendarWrite:  writes,
		CalendarDelete: writes,
		ContactsRead:   contactsEnabled,
		ContactsWrite:  contactsEnabled && writes,
		ContactsDelete: contactsEnabled && writes,
		MailRead:       mailEnabled,
		MailMutate:     mailEnabled && mailMutations && writes,
		MailTrash:      mailEnabled && mailMutations && writes,
		MailSend:       mailEnabled && mailSend && writes,
	})
}

// Register installs the Calendar tools and icloud_capabilities of the test plan
// NewCapabilityPlan(readOnly, false, false, false, false).
func Register(s *server.MCPServer, deps Deps, readOnly bool) {
	RegisterUnified(s, deps, NewCapabilityPlan(readOnly, false, false, false, false))
}
