// Package contacts implements bounded iCloud Contacts access over CardDAV.
package contacts

import "context"

// Aggregate Contacts search work bounds. A scoped multi-book search carries one
// budget across every authorized address book.
const (
	MaxCardsScanned = 2000
	MaxReportBytes  = 32 << 20
)

// MaxPhotoBytes bounds the decoded photo a caller can write. iCloud refused a
// photo of 247731 bytes for the test address book.
const MaxPhotoBytes = 200 << 10

// TypedValue is a labeled contact value such as an email address or phone.
// Label holds the Apple label of a grouped property: a stable enum value for a
// standard label such as home or work, or the custom label text.
type TypedValue struct {
	Type  string `json:"type,omitempty"`
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}

// RelatedName is one labeled X-ABRELATEDNAMES value.
type RelatedName struct {
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}

// ContactDate is one labeled X-ABDATE date, for example an anniversary.
type ContactDate struct {
	Type  string `json:"type,omitempty"`
	Label string `json:"label,omitempty"`
	Date  string `json:"date"`
}

// SocialProfile is one labeled X-SOCIALPROFILE entry. Type names the service.
type SocialProfile struct {
	Type  string `json:"type,omitempty"`
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
}

// PhotoInfo describes the stored photo without returning its bytes. Reference
// is inline when the card carries the image and remote when iCloud stored only
// a URI reference. SizeBytes and SHA256 describe inline bytes only.
type PhotoInfo struct {
	Reference string `json:"reference"`
	MIMEType  string `json:"mimeType,omitempty"`
	SizeBytes int    `json:"sizeBytes,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
}

// PhotoImage is an inline photo returned only when a caller asks for it.
type PhotoImage struct {
	MIMEType string
	Data     []byte
}

// PhotoInput is one inline PNG or JPEG image to write.
type PhotoInput struct {
	MIMEType   string `json:"mime_type"`
	DataBase64 string `json:"data_base64"`
}

// StructuredName contains the five components of the vCard N property.
type StructuredName struct {
	FamilyName      string `json:"familyName,omitempty"`
	GivenName       string `json:"givenName,omitempty"`
	AdditionalName  string `json:"additionalName,omitempty"`
	HonorificPrefix string `json:"honorificPrefix,omitempty"`
	HonorificSuffix string `json:"honorificSuffix,omitempty"`
}

// PostalAddress is a labeled, structured vCard ADR value.
type PostalAddress struct {
	Type            string `json:"type,omitempty"`
	Label           string `json:"label,omitempty"`
	PostOfficeBox   string `json:"postOfficeBox,omitempty"`
	ExtendedAddress string `json:"extendedAddress,omitempty"`
	StreetAddress   string `json:"streetAddress,omitempty"`
	Locality        string `json:"locality,omitempty"`
	Region          string `json:"region,omitempty"`
	PostalCode      string `json:"postalCode,omitempty"`
	Country         string `json:"country,omitempty"`
}

// AddressBook is a discovered CardDAV address book. Identifier is opaque and
// is the only value callers may use to select the collection.
type AddressBook struct {
	Identifier        string   `json:"identifier"`
	Name              string   `json:"name"`
	Description       string   `json:"description,omitempty"`
	SupportedVersions []string `json:"supportedVersions,omitempty"`
	WriteVersion      string   `json:"writeVersion,omitempty"`
	MaxResourceSize   int64    `json:"maxResourceSize,omitempty"`
}

// ContactSummary is the bounded result model used by SearchContacts.
type ContactSummary struct {
	AddressBook     string            `json:"addressBook"`
	UID             string            `json:"uid"`
	ETag            string            `json:"etag,omitempty"`
	DisplayName     string            `json:"displayName"`
	Organization    string            `json:"organization,omitempty"`
	Emails          []TypedValue      `json:"emails,omitempty"`
	Phones          []TypedValue      `json:"phones,omitempty"`
	IsGroup         bool              `json:"isGroup,omitempty"`
	TruncatedFields []FieldTruncation `json:"truncatedFields,omitempty"`
	// MatchedFieldOmitted is true when the search filter matched a raw value
	// that the bounded output did not include.
	MatchedFieldOmitted bool `json:"matchedFieldOmitted,omitempty"`
}

// Contact is a modeled full contact. Raw vCard data and PHOTO bytes are
// deliberately not exposed (payload and PII budget). HasPhoto reports whether
// a PHOTO property is present so agents can know an avatar exists without
// receiving its bytes.
type Contact struct {
	ContactSummary
	Version           string          `json:"version"`
	Name              *StructuredName `json:"name,omitempty"`
	Title             string          `json:"title,omitempty"`
	Nickname          string          `json:"nickname,omitempty"`
	Birthday          string          `json:"birthday,omitempty"`
	Department        string          `json:"department,omitempty"`
	ShowAs            string          `json:"showAs,omitempty"`
	RelatedNames      []RelatedName   `json:"relatedNames,omitempty"`
	OtherDates        []ContactDate   `json:"otherDates,omitempty"`
	SocialProfiles    []SocialProfile `json:"socialProfiles,omitempty"`
	IMPP              []TypedValue    `json:"impp,omitempty"`
	Addresses         []PostalAddress `json:"addresses,omitempty"`
	URLs              []TypedValue    `json:"urls,omitempty"`
	Notes             string          `json:"notes,omitempty"`
	HasPhoto          bool            `json:"hasPhoto,omitempty"`
	Photo             *PhotoInfo      `json:"photo,omitempty"`
	UnsupportedFields []string        `json:"unsupportedFields,omitempty"`
}

// SearchOptions selects address books and applies bounded local filters.
type SearchOptions struct {
	AddressBook   string `json:"address_book,omitempty"`
	Query         string `json:"query,omitempty"`
	Email         string `json:"email,omitempty"`
	Phone         string `json:"phone,omitempty"`
	IncludeGroups bool   `json:"include_groups,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	// RemainingCards and RemainingBytes carry a caller-owned aggregate scan
	// budget across several address books. Zero means the full default.
	RemainingCards int   `json:"-"`
	RemainingBytes int64 `json:"-"`
	// PageAll keeps the complete bounded match set for a cursor page instead
	// of truncating to Limit. The caller applies the page size.
	PageAll bool `json:"-"`
}

// SearchResult reports summaries and whether either result or scan bounds
// prevented a complete response. UndecodableCards counts the scanned cards that
// did not decode. They are not in Contacts, and the filters never saw them.
type SearchResult struct {
	Contacts         []ContactSummary `json:"contacts"`
	Truncated        bool             `json:"truncated,omitempty"`
	ScanLimitReached bool             `json:"scanLimitReached,omitempty"`
	UndecodableCards int              `json:"undecodableCards,omitempty"`
	// ScannedCards and UsedBytes report the work this call consumed, so a
	// caller can carry one aggregate budget across books.
	ScannedCards int    `json:"-"`
	UsedBytes    int64  `json:"-"`
	NextCursor   string `json:"nextCursor,omitempty"`
}

// CreateContactInput contains the editable vCard 3.0 fields accepted on create.
type CreateContactInput struct {
	AddressBook    string          `json:"address_book"`
	DisplayName    string          `json:"display_name,omitempty"`
	Name           StructuredName  `json:"name,omitempty"`
	Organization   string          `json:"organization,omitempty"`
	Department     string          `json:"department,omitempty"`
	Title          string          `json:"title,omitempty"`
	Nickname       string          `json:"nickname,omitempty"`
	Birthday       string          `json:"birthday,omitempty"`
	ShowAs         string          `json:"show_as,omitempty"`
	RelatedNames   []RelatedName   `json:"related_names,omitempty"`
	OtherDates     []ContactDate   `json:"other_dates,omitempty"`
	SocialProfiles []SocialProfile `json:"social_profiles,omitempty"`
	IMPP           []TypedValue    `json:"impp,omitempty"`
	Photo          *PhotoInput     `json:"photo,omitempty"`
	Notes          string          `json:"notes,omitempty"`
	Emails         []TypedValue    `json:"emails,omitempty"`
	Phones         []TypedValue    `json:"phones,omitempty"`
	Addresses      []PostalAddress `json:"addresses,omitempty"`
	URLs           []TypedValue    `json:"urls,omitempty"`
	ClientUID      string          `json:"client_uid,omitempty"`
}

// ContactPatch uses pointers to distinguish omitted fields from explicit
// empty values. A pointer to an empty slice clears that repeated property.
type ContactPatch struct {
	DisplayName    *string          `json:"display_name,omitempty"`
	Name           *StructuredName  `json:"name,omitempty"`
	Organization   *string          `json:"organization,omitempty"`
	Department     *string          `json:"department,omitempty"`
	Title          *string          `json:"title,omitempty"`
	Nickname       *string          `json:"nickname,omitempty"`
	Birthday       *string          `json:"birthday,omitempty"`
	ShowAs         *string          `json:"show_as,omitempty"`
	Notes          *string          `json:"notes,omitempty"`
	RelatedNames   *[]RelatedName   `json:"related_names,omitempty"`
	OtherDates     *[]ContactDate   `json:"other_dates,omitempty"`
	SocialProfiles *[]SocialProfile `json:"social_profiles,omitempty"`
	IMPP           *[]TypedValue    `json:"impp,omitempty"`
	Emails         *[]TypedValue    `json:"emails,omitempty"`
	Phones         *[]TypedValue    `json:"phones,omitempty"`
	Addresses      *[]PostalAddress `json:"addresses,omitempty"`
	URLs           *[]TypedValue    `json:"urls,omitempty"`
	// Photo sets an inline image. RemovePhoto deletes the stored photo and is
	// refused together with Photo.
	Photo       *PhotoInput `json:"photo,omitempty"`
	RemovePhoto bool        `json:"remove_photo,omitempty"`
}

// UpdateContactInput identifies a contact and supplies a field patch. ETag is
// optional, but when present it is used instead of the ETag from the full GET.
type UpdateContactInput struct {
	AddressBook string       `json:"address_book"`
	UID         string       `json:"uid"`
	ETag        string       `json:"etag,omitempty"`
	Patch       ContactPatch `json:"patch"`
}

// DeleteContactInput identifies a contact for conditional deletion.
type DeleteContactInput struct {
	AddressBook string `json:"address_book"`
	UID         string `json:"uid"`
	ETag        string `json:"etag,omitempty"`
	DryRun      bool   `json:"dry_run,omitempty"`
}

// CreateResult describes a definitively applied create.
type CreateResult struct {
	AddressBook      string `json:"addressBook"`
	UID              string `json:"uid"`
	ETag             string `json:"etag,omitempty"`
	ResultIncomplete bool   `json:"resultIncomplete,omitempty"`
	Warning          string `json:"warning,omitempty"`
	// Reconciled is true when a supplied client_uid already identified a
	// contact with identical modeled content. No second resource was created.
	Reconciled bool `json:"reconciled,omitempty"`
}

// UpdateResult describes a definitively applied update.
type UpdateResult struct {
	AddressBook      string `json:"addressBook"`
	UID              string `json:"uid"`
	ETag             string `json:"etag,omitempty"`
	ResultIncomplete bool   `json:"resultIncomplete,omitempty"`
	Warning          string `json:"warning,omitempty"`
}

// DeleteResult describes a delete or dry-run result.
type DeleteResult struct {
	AddressBook string `json:"addressBook"`
	UID         string `json:"uid"`
	DryRun      bool   `json:"dryRun,omitempty"`
	WouldDelete bool   `json:"wouldDelete,omitempty"`
}

// ContactGroupSummary is one Apple group card with its stored member count.
// The count includes members whose contact no longer exists.
type ContactGroupSummary struct {
	AddressBook string `json:"addressBook"`
	UID         string `json:"uid"`
	ETag        string `json:"etag,omitempty"`
	Name        string `json:"name"`
	MemberCount int    `json:"memberCount"`
}

// ContactGroupList is the bounded result of ListContactGroups. UndecodableCards
// counts the scanned cards that did not decode, so each could be a group.
type ContactGroupList struct {
	Count            int                   `json:"count"`
	Groups           []ContactGroupSummary `json:"groups"`
	Truncated        bool                  `json:"truncated,omitempty"`
	UndecodableCards int                   `json:"undecodableCards,omitempty"`
}

// GroupMember is one group member resolved to an existing contact.
type GroupMember struct {
	UID         string `json:"uid"`
	DisplayName string `json:"displayName,omitempty"`
}

// ContactGroup is one group with its members resolved to contacts. A member
// whose contact no longer exists is hidden and counted in DanglingMembers.
type ContactGroup struct {
	AddressBook     string        `json:"addressBook"`
	UID             string        `json:"uid"`
	ETag            string        `json:"etag,omitempty"`
	Name            string        `json:"name"`
	MemberCount     int           `json:"memberCount"`
	Members         []GroupMember `json:"members"`
	DanglingMembers int           `json:"danglingMembers,omitempty"`
	Truncated       bool          `json:"truncated,omitempty"`
}

// CreateContactGroupInput creates one group card in an address book.
type CreateContactGroupInput struct {
	AddressBook string   `json:"address_book"`
	Name        string   `json:"name"`
	MemberUIDs  []string `json:"member_uids,omitempty"`
	ClientUID   string   `json:"client_uid,omitempty"`
}

// UpdateContactGroupInput renames a group or adds and removes its members. A
// nil Name keeps the current name.
type UpdateContactGroupInput struct {
	AddressBook   string   `json:"address_book"`
	UID           string   `json:"uid"`
	ETag          string   `json:"etag,omitempty"`
	Name          *string  `json:"name,omitempty"`
	AddMembers    []string `json:"add_members,omitempty"`
	RemoveMembers []string `json:"remove_members,omitempty"`
}

// DeleteContactGroupInput deletes one group card. It never deletes a member.
type DeleteContactGroupInput struct {
	AddressBook string `json:"address_book"`
	UID         string `json:"uid"`
	ETag        string `json:"etag,omitempty"`
	DryRun      bool   `json:"dry_run,omitempty"`
}

// CreateContactGroupResult describes a definitively applied group create.
type CreateContactGroupResult struct {
	AddressBook      string `json:"addressBook"`
	UID              string `json:"uid"`
	ETag             string `json:"etag,omitempty"`
	ResultIncomplete bool   `json:"resultIncomplete,omitempty"`
	Warning          string `json:"warning,omitempty"`
}

// UpdateContactGroupResult describes a definitively applied group update.
type UpdateContactGroupResult struct {
	AddressBook      string `json:"addressBook"`
	UID              string `json:"uid"`
	ETag             string `json:"etag,omitempty"`
	MemberCount      int    `json:"memberCount"`
	ResultIncomplete bool   `json:"resultIncomplete,omitempty"`
	Warning          string `json:"warning,omitempty"`
}

// DeleteContactGroupResult describes a group delete or dry run.
type DeleteContactGroupResult struct {
	AddressBook string `json:"addressBook"`
	UID         string `json:"uid"`
	DryRun      bool   `json:"dryRun,omitempty"`
	WouldDelete bool   `json:"wouldDelete,omitempty"`
}

// Service is the Contacts API consumed by MCP integration and test doubles.
// GetContactChangesInput asks for the changes of one book since a sealed sync
// token, or the next page of a truncated change set. Set at most one of
// SyncToken and Continuation; neither asks for a baseline token.
type GetContactChangesInput struct {
	AddressBook  string `json:"address_book"`
	SyncToken    string `json:"sync_token,omitempty"`
	Continuation string `json:"continuation,omitempty"`
}

// ContactChange is one resource reported by a CardDAV sync-collection report.
// A deleted resource has no UID, because the server reports only its href.
// A changed resource whose card does not decode has no UID and no display
// name either; Undecodable marks it so that one bad card does not stop the
// change read.
type ContactChange struct {
	UID         string `json:"uid,omitempty"`
	ETag        string `json:"etag,omitempty"`
	DisplayName string `json:"displayName,omitempty"`
	Deleted     bool   `json:"deleted,omitempty"`
	Undecodable bool   `json:"undecodable,omitempty"`
	Resource    string `json:"resource"`
}

// ContactChanges is the bounded result of GetContactChanges. A truncated page
// carries Continuation instead of SyncToken: the token would let the caller skip
// the changes the page did not deliver.
type ContactChanges struct {
	AddressBook string          `json:"addressBook"`
	SyncToken   string          `json:"syncToken"`
	Changes     []ContactChange `json:"changes"`
	Unresolved  int             `json:"unresolved,omitempty"`
	Truncated   bool            `json:"truncated,omitempty"`
	// Continuation continues a truncated change read. It is opaque and bound
	// to this address book.
	Continuation string   `json:"continuation,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
}

type Service interface {
	ListAddressBooks(ctx context.Context) ([]AddressBook, error)
	SearchContacts(ctx context.Context, opts SearchOptions) (SearchResult, error)
	GetContact(ctx context.Context, addressBook, uid string) (*Contact, error)
	GetContactWithPhoto(ctx context.Context, addressBook, uid string) (*Contact, *PhotoImage, error)
	CreateContact(ctx context.Context, input *CreateContactInput) (CreateResult, error)
	UpdateContact(ctx context.Context, input *UpdateContactInput) (UpdateResult, error)
	DeleteContact(ctx context.Context, input *DeleteContactInput) (DeleteResult, error)
	ListContactGroups(ctx context.Context, addressBook string) (ContactGroupList, error)
	GetContactGroup(ctx context.Context, addressBook, uid string) (*ContactGroup, error)
	CreateContactGroup(ctx context.Context, input *CreateContactGroupInput) (CreateContactGroupResult, error)
	UpdateContactGroup(ctx context.Context, input *UpdateContactGroupInput) (UpdateContactGroupResult, error)
	DeleteContactGroup(ctx context.Context, input *DeleteContactGroupInput) (DeleteContactGroupResult, error)
	GetContactChanges(ctx context.Context, input *GetContactChangesInput) (ContactChanges, error)
}
