package mcptools

import (
	"context"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/reminders"
)

func newICloudCapabilitiesTool(plan CapabilityPlan) mcp.Tool {
	if plan.MapsEnabled() {
		// Only a Maps configuration gets the Maps fields, so the tools/list
		// bytes of every other configuration stay unchanged.
		return newTool("icloud_capabilities",
			mcp.WithOutputSchema[icloudCapabilitiesMapsResponse](),
			mcp.WithDescription("Returns enabled local iCloud domains and tools without network access or account data. With Reminders enabled, it asks the local macOS helper for its status with a short timeout."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
		)
	}
	if plan.RemindersEnabled() {
		// Only a Reminders configuration gets the extended shape, so the
		// tools/list bytes of every other configuration stay unchanged.
		return newTool("icloud_capabilities",
			mcp.WithOutputSchema[icloudCapabilitiesRemindersResponse](),
			mcp.WithDescription("Returns enabled local iCloud domains and tools without network access or account data. With Reminders enabled, it asks the local macOS helper for its status with a short timeout."),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithIdempotentHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
		)
	}
	return newTool("icloud_capabilities",
		mcp.WithOutputSchema[icloudCapabilitiesResponse](),
		mcp.WithDescription("Returns enabled local iCloud domains and tools without network access or account data."),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
	)
}

type icloudDomains struct {
	Calendar bool `json:"calendar"`
	Contacts bool `json:"contacts"`
	Mail     bool `json:"mail"`
	Drive    bool `json:"drive,omitempty"`
	Photos   bool `json:"photos,omitempty"`
	Music    bool `json:"music,omitempty"`
}

type icloudCapabilityGroups struct {
	CalendarRead   bool `json:"calendarRead"`
	CalendarWrite  bool `json:"calendarWrite"`
	CalendarDelete bool `json:"calendarDelete"`
	ContactsRead   bool `json:"contactsRead"`
	ContactsWrite  bool `json:"contactsWrite"`
	ContactsDelete bool `json:"contactsDelete"`
	MailRead       bool `json:"mailRead"`
	MailMutation   bool `json:"mailMutation"`
	MailTrash      bool `json:"mailTrash"`
	MailSend       bool `json:"mailSend"`
	MailReply      bool `json:"mailReply"`
	// Attachment and draft groups appear only when granted, so the default
	// capability output is unchanged.
	MailAttachmentsRead bool `json:"mailAttachmentsRead,omitempty"`
	MailAttachmentsSend bool `json:"mailAttachmentsSend,omitempty"`
	MailDrafts          bool `json:"mailDrafts,omitempty"`
	MailMailboxesWrite  bool `json:"mailMailboxesWrite,omitempty"`
	MailMailboxesDelete bool `json:"mailMailboxesDelete,omitempty"`
	DriveRead           bool `json:"driveRead,omitempty"`
	DriveWrite          bool `json:"driveWrite,omitempty"`
	DriveDelete         bool `json:"driveDelete,omitempty"`
	PhotosRead          bool `json:"photosRead,omitempty"`
	PhotosWrite         bool `json:"photosWrite,omitempty"`
	MusicRead           bool `json:"musicRead,omitempty"`
	MusicWrite          bool `json:"musicWrite,omitempty"`
}

type icloudCapabilitiesResponse struct {
	Version           string                 `json:"version"`
	ReadOnly          bool                   `json:"readOnly"`
	HealthcheckActive bool                   `json:"healthcheckActive"`
	Domains           icloudDomains          `json:"domains"`
	CapabilityGroups  icloudCapabilityGroups `json:"capabilityGroups"`
	Tools             []string               `json:"tools"`
	ToolCount         int                    `json:"toolCount"`
}

// icloudCapabilitiesMapsResponse is the shape of a Maps configuration. It
// holds the base fields, the Maps fields, and the Reminders fields as optional
// values, so a Maps and Reminders configuration loses nothing.
type icloudCapabilitiesMapsResponse struct {
	Version           string                         `json:"version"`
	ReadOnly          bool                           `json:"readOnly"`
	HealthcheckActive bool                           `json:"healthcheckActive"`
	Domains           icloudDomainsWithMaps          `json:"domains"`
	CapabilityGroups  icloudCapabilityGroupsWithMaps `json:"capabilityGroups"`
	Reminders         *remindersAvailability         `json:"reminders,omitempty"`
	Tools             []string                       `json:"tools"`
	ToolCount         int                            `json:"toolCount"`
}

type icloudDomainsWithMaps struct {
	icloudDomains
	Reminders bool `json:"reminders,omitempty"`
	Maps      bool `json:"maps"`
}

type icloudCapabilityGroupsWithMaps struct {
	icloudCapabilityGroups
	RemindersRead        bool `json:"remindersRead,omitempty"`
	RemindersWrite       bool `json:"remindersWrite,omitempty"`
	RemindersDelete      bool `json:"remindersDelete,omitempty"`
	RemindersLists       bool `json:"remindersLists,omitempty"`
	RemindersListsDelete bool `json:"remindersListsDelete,omitempty"`
	MapsRead             bool `json:"mapsRead"`
}

// icloudDomainsWithReminders, icloudCapabilityGroupsWithReminders and
// icloudCapabilitiesRemindersResponse repeat the base fields and add the
// Reminders fields. They are used only when Reminders are configured.
type icloudDomainsWithReminders struct {
	Calendar  bool `json:"calendar"`
	Contacts  bool `json:"contacts"`
	Mail      bool `json:"mail"`
	Reminders bool `json:"reminders"`
}

type icloudCapabilityGroupsWithReminders struct {
	CalendarRead         bool `json:"calendarRead"`
	CalendarWrite        bool `json:"calendarWrite"`
	CalendarDelete       bool `json:"calendarDelete"`
	ContactsRead         bool `json:"contactsRead"`
	ContactsWrite        bool `json:"contactsWrite"`
	ContactsDelete       bool `json:"contactsDelete"`
	MailRead             bool `json:"mailRead"`
	MailMutation         bool `json:"mailMutation"`
	MailTrash            bool `json:"mailTrash"`
	MailSend             bool `json:"mailSend"`
	MailReply            bool `json:"mailReply"`
	MailAttachmentsRead  bool `json:"mailAttachmentsRead,omitempty"`
	MailAttachmentsSend  bool `json:"mailAttachmentsSend,omitempty"`
	MailDrafts           bool `json:"mailDrafts,omitempty"`
	MailMailboxesWrite   bool `json:"mailMailboxesWrite,omitempty"`
	MailMailboxesDelete  bool `json:"mailMailboxesDelete,omitempty"`
	RemindersRead        bool `json:"remindersRead"`
	RemindersWrite       bool `json:"remindersWrite"`
	RemindersDelete      bool `json:"remindersDelete"`
	RemindersLists       bool `json:"remindersLists,omitempty"`
	RemindersListsDelete bool `json:"remindersListsDelete,omitempty"`
}

// remindersAvailability is the lazy helper status. Reason is a stable
// string such as not_darwin, helper_not_found, or tcc_denied.
type remindersAvailability struct {
	Available     bool   `json:"available"`
	Reason        string `json:"reason,omitempty"`
	Authorization string `json:"authorization,omitempty"`
}

type icloudCapabilitiesRemindersResponse struct {
	Version           string                              `json:"version"`
	ReadOnly          bool                                `json:"readOnly"`
	HealthcheckActive bool                                `json:"healthcheckActive"`
	Domains           icloudDomainsWithReminders          `json:"domains"`
	CapabilityGroups  icloudCapabilityGroupsWithReminders `json:"capabilityGroups"`
	Reminders         remindersAvailability               `json:"reminders"`
	Tools             []string                            `json:"tools"`
	ToolCount         int                                 `json:"toolCount"`
}

func icloudCapabilitiesHandler(deps Deps, plan CapabilityPlan) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		_ = req
		version := deps.Version
		if version == "" {
			version = "dev"
		}
		tools := plan.RegisteredTools()
		if plan.MapsEnabled() {
			response := icloudCapabilitiesMapsResponse{
				Version:           version,
				ReadOnly:          plan.ReadOnly(),
				HealthcheckActive: deps.HealthEnabled,
				Domains: icloudDomainsWithMaps{
					icloudDomains: icloudDomains{
						Calendar: plan.CalendarReadEnabled() || plan.CalendarWritesEnabled(),
						Contacts: plan.ContactsEnabled(),
						Mail:     plan.MailEnabled(),
						Drive:    plan.DriveEnabled(),
						Photos:   plan.PhotosEnabled(),
					},
					Reminders: plan.RemindersEnabled(),
					Maps:      true,
				},
				CapabilityGroups: icloudCapabilityGroupsWithMaps{
					icloudCapabilityGroups: icloudCapabilityGroups{
						CalendarRead:        plan.CalendarReadEnabled(),
						CalendarWrite:       plan.CalendarCreateUpdateEnabled(),
						CalendarDelete:      plan.CalendarDeleteEnabled(),
						ContactsRead:        plan.ContactsReadEnabled(),
						ContactsWrite:       plan.ContactsCreateUpdateEnabled(),
						ContactsDelete:      plan.ContactsDeleteEnabled(),
						MailRead:            plan.MailReadEnabled(),
						MailMutation:        plan.MailMutationsEnabled(),
						MailTrash:           plan.MailTrashEnabled(),
						MailSend:            plan.MailSendEnabled(),
						MailReply:           plan.MailReplyEnabled(),
						MailAttachmentsRead: plan.MailAttachmentsReadEnabled(),
						MailAttachmentsSend: plan.MailAttachmentsSendEnabled(),
						MailDrafts:          plan.MailDraftsEnabled(),
						MailMailboxesWrite:  plan.MailMailboxesWriteEnabled(),
						MailMailboxesDelete: plan.MailMailboxesDeleteEnabled(),
						DriveRead:           plan.DriveReadEnabled(),
						DriveWrite:          plan.DriveWriteEnabled(),
						DriveDelete:         plan.DriveDeleteEnabled(),
						PhotosRead:          plan.PhotosReadEnabled(),
						PhotosWrite:         plan.PhotosWriteEnabled(),
					},
					RemindersRead:        plan.RemindersReadEnabled(),
					RemindersWrite:       plan.RemindersWriteEnabled(),
					RemindersDelete:      plan.RemindersDeleteEnabled(),
					RemindersLists:       plan.RemindersListsEnabled(),
					RemindersListsDelete: plan.RemindersListsDeleteEnabled(),
					MapsRead:             plan.MapsReadEnabled(),
				},
				Tools:     tools,
				ToolCount: len(tools),
			}
			if plan.RemindersEnabled() {
				status := remindersStatus(ctx, deps.RemindersService)
				response.Reminders = &status
			}
			return writeJSON(deps.Redactor, response), nil
		}
		if plan.RemindersEnabled() {
			return writeJSON(deps.Redactor, icloudCapabilitiesRemindersResponse{
				Version:           version,
				ReadOnly:          plan.ReadOnly(),
				HealthcheckActive: deps.HealthEnabled,
				Domains: icloudDomainsWithReminders{
					Calendar:  plan.CalendarReadEnabled() || plan.CalendarWritesEnabled(),
					Contacts:  plan.ContactsEnabled(),
					Mail:      plan.MailEnabled(),
					Reminders: true,
				},
				CapabilityGroups: icloudCapabilityGroupsWithReminders{
					CalendarRead:         plan.CalendarReadEnabled(),
					CalendarWrite:        plan.CalendarCreateUpdateEnabled(),
					CalendarDelete:       plan.CalendarDeleteEnabled(),
					ContactsRead:         plan.ContactsReadEnabled(),
					ContactsWrite:        plan.ContactsCreateUpdateEnabled(),
					ContactsDelete:       plan.ContactsDeleteEnabled(),
					MailRead:             plan.MailReadEnabled(),
					MailMutation:         plan.MailMutationsEnabled(),
					MailTrash:            plan.MailTrashEnabled(),
					MailSend:             plan.MailSendEnabled(),
					MailReply:            plan.MailReplyEnabled(),
					MailAttachmentsRead:  plan.MailAttachmentsReadEnabled(),
					MailAttachmentsSend:  plan.MailAttachmentsSendEnabled(),
					MailDrafts:           plan.MailDraftsEnabled(),
					MailMailboxesWrite:   plan.MailMailboxesWriteEnabled(),
					MailMailboxesDelete:  plan.MailMailboxesDeleteEnabled(),
					RemindersRead:        plan.RemindersReadEnabled(),
					RemindersWrite:       plan.RemindersWriteEnabled(),
					RemindersDelete:      plan.RemindersDeleteEnabled(),
					RemindersLists:       plan.RemindersListsEnabled(),
					RemindersListsDelete: plan.RemindersListsDeleteEnabled(),
				},
				Reminders: remindersStatus(ctx, deps.RemindersService),
				Tools:     tools,
				ToolCount: len(tools),
			}), nil
		}
		return writeJSON(deps.Redactor, icloudCapabilitiesResponse{
			Version:           version,
			ReadOnly:          plan.ReadOnly(),
			HealthcheckActive: deps.HealthEnabled,
			Domains: icloudDomains{
				Calendar: plan.CalendarReadEnabled() || plan.CalendarWritesEnabled(),
				Contacts: plan.ContactsEnabled(),
				Mail:     plan.MailEnabled(),
				Drive:    plan.DriveEnabled(),
				Photos:   plan.PhotosEnabled(),
				Music:    plan.MusicEnabled(),
			},
			CapabilityGroups: icloudCapabilityGroups{
				CalendarRead:        plan.CalendarReadEnabled(),
				CalendarWrite:       plan.CalendarCreateUpdateEnabled(),
				CalendarDelete:      plan.CalendarDeleteEnabled(),
				ContactsRead:        plan.ContactsReadEnabled(),
				ContactsWrite:       plan.ContactsCreateUpdateEnabled(),
				ContactsDelete:      plan.ContactsDeleteEnabled(),
				MailRead:            plan.MailReadEnabled(),
				MailMutation:        plan.MailMutationsEnabled(),
				MailTrash:           plan.MailTrashEnabled(),
				MailSend:            plan.MailSendEnabled(),
				MailReply:           plan.MailReplyEnabled(),
				MailAttachmentsRead: plan.MailAttachmentsReadEnabled(),
				MailAttachmentsSend: plan.MailAttachmentsSendEnabled(),
				MailDrafts:          plan.MailDraftsEnabled(),
				MailMailboxesWrite:  plan.MailMailboxesWriteEnabled(),
				MailMailboxesDelete: plan.MailMailboxesDeleteEnabled(),
				DriveRead:           plan.DriveReadEnabled(),
				DriveWrite:          plan.DriveWriteEnabled(),
				DriveDelete:         plan.DriveDeleteEnabled(),
				PhotosRead:          plan.PhotosReadEnabled(),
				PhotosWrite:         plan.PhotosWriteEnabled(),
				MusicRead:           plan.MusicReadEnabled(),
				MusicWrite:          plan.MusicWriteEnabled(),
			},
			Tools:     tools,
			ToolCount: len(tools),
		}), nil
	}
}

// remindersStatusTimeout bounds the lazy helper status query. It covers the
// 5 s socket poll of a first launch and the status exchange.
const remindersStatusTimeout = 7 * time.Second

// remindersStatus asks the helper for its status. It runs only inside the
// capabilities tool, never at startup.
func remindersStatus(ctx context.Context, service RemindersService) remindersAvailability {
	if isNilDependency(service) {
		return remindersAvailability{Reason: reminders.ReasonHelperNotFound}
	}
	ctx, cancel := context.WithTimeout(ctx, remindersStatusTimeout)
	defer cancel()
	status, err := service.Status(ctx)
	if err != nil {
		typed := reminders.AsError(err)
		if typed == nil {
			return remindersAvailability{Reason: string(reminders.CodeInternal)}
		}
		reason := typed.Reason
		if reason == "" {
			reason = string(typed.Code)
		}
		return remindersAvailability{Reason: reason}
	}
	authorization := status.Authorization
	reason := reminders.AuthorizationReason(authorization)
	if reason == "tcc_unknown" {
		authorization = ""
	}
	return remindersAvailability{Available: reason == "", Reason: reason, Authorization: authorization}
}
