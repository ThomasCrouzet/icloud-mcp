package main

import (
	"github.com/ThomasCrouzet/icloud-mcp/internal/config"
	"github.com/ThomasCrouzet/icloud-mcp/internal/mcptools"
)

// testCapabilityPlan builds a test plan from five switches through
// mcptools.NewCapabilityPlanFromConfig, so every test runs on a plan that
// production can build. Calendar read is always on. Without read-only,
// Calendar write and delete are on, Contacts write and delete follow
// contactsEnabled, and Mail mutate, trash, and send follow their switches.
func testCapabilityPlan(readOnly, contactsEnabled, mailEnabled, mailMutations, mailSend bool) mcptools.CapabilityPlan {
	writes := !readOnly
	return mcptools.NewCapabilityPlanFromConfig(readOnly, config.CapabilitySet{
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
