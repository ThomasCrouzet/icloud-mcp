package contacts

import (
	"bytes"
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/emersion/go-vcard"
)

// Apple membership properties. A group is a vCard 3.0 card with the group kind
// and one member property per member contact.
const (
	appleMemberField  = "X-ADDRESSBOOKSERVER-MEMBER"
	groupMemberPrefix = "urn:uuid:"
	maxGroupMembers   = 100
	maxGroups         = 100
)

// groupMemberValue renders the stored member value of one contact UID.
func groupMemberValue(uid string) string {
	return groupMemberPrefix + uid
}

// groupMemberUIDs decodes the member UIDs of a group card. A value that does
// not use the urn:uuid form is not a member reference and stays unmodeled.
func groupMemberUIDs(card vcard.Card) []string {
	fields := card[appleMemberField]
	uids := make([]string, 0, len(fields))
	for _, field := range fields {
		if field == nil {
			continue
		}
		value := strings.TrimSpace(field.Value)
		if len(value) < len(groupMemberPrefix) || !strings.EqualFold(value[:len(groupMemberPrefix)], groupMemberPrefix) {
			continue
		}
		uid := strings.TrimSpace(value[len(groupMemberPrefix):])
		if uid != "" {
			uids = append(uids, uid)
		}
	}
	return uids
}

func groupName(view cardView) string {
	if name := preferredFormattedName(view.card); name != "" {
		return truncateUTF8(decodeTextValue(name), maxDisplayNameBytes)
	}
	return truncateUTF8(displayName(view), maxDisplayNameBytes)
}

// uidQueryMany builds one any-of UID query for bounded member resolution.
func uidQueryMany(uids []string, limit int) string {
	var filters strings.Builder
	for _, uid := range uids {
		filters.WriteString(`<C:prop-filter name="UID"><C:text-match collation="i;unicode-casemap" match-type="equals">` +
			xmlEscape(uid) + `</C:text-match></C:prop-filter>`)
	}
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` +
		`<D:prop><D:getetag/><C:address-data/></D:prop>` +
		`<C:filter test="anyof">` + filters.String() + `</C:filter>` +
		`<C:limit><C:nresults>` + strconv.Itoa(limit) + `</C:nresults></C:limit>` +
		`</C:addressbook-query>`
}

// resolveContactNames maps each requested UID to the display name of the
// contact that carries it. A UID with no exact match is absent from the map. A
// card that does not decode fails the lookup: if it were skipped, a read would
// count its member as deleted and a write would refuse it as unknown.
func (c *Client) resolveContactNames(ctx context.Context, book bookRecord, uids []string) (map[string]string, error) {
	names := make(map[string]string, len(uids))
	if len(uids) == 0 {
		return names, nil
	}
	limit := len(uids) + 1
	objects, overflow, _, err := c.report(ctx, book, uidQueryMany(uids, limit), limit, maxReportBytes)
	if err != nil {
		return nil, err
	}
	if overflow {
		return nil, newError(CodePartialFailure, 0, "group member lookup was truncated")
	}
	seen := make(map[string]bool, len(objects))
	for _, object := range objects {
		uid := object.card.Value(vcard.FieldUID)
		if seen[uid] {
			return nil, newError(CodeProtocolError, 0, "group member lookup returned a duplicate UID")
		}
		seen[uid] = true
		names[uid] = truncateUTF8(displayName(newCardView(object.card, object.raw)), maxDisplayNameBytes)
	}
	return names, nil
}

// requireMembers refuses a member UID that does not resolve to an existing
// contact in the same address book. iCloud keeps a member whose contact was
// later deleted, and an update preserves it, but a caller never adds one.
func (c *Client) requireMembers(ctx context.Context, book bookRecord, uids []string, field string) error {
	if len(uids) == 0 {
		return nil
	}
	resolved, err := c.resolveContactNames(ctx, book, uids)
	if err != nil {
		return err
	}
	for _, uid := range uids {
		if _, ok := resolved[uid]; !ok {
			return validationError(field + " contains a UID that is not a contact in the address book")
		}
	}
	return nil
}

// ListContactGroups returns the group cards of one book, or of every book when
// addressBook is empty, within the shared card and byte scan bounds.
func (c *Client) ListContactGroups(ctx context.Context, addressBook string) (ContactGroupList, error) {
	var books []bookRecord
	if addressBook != "" {
		book, err := c.book(ctx, addressBook)
		if err != nil {
			return ContactGroupList{}, err
		}
		books = []bookRecord{book}
	} else {
		if err := c.discover(ctx); err != nil {
			return ContactGroupList{}, err
		}
		books = append([]bookRecord(nil), c.state.books...)
	}
	remainingCards := maxCardsScanned
	remainingBytes := int64(maxReportBytes)
	truncated := false
	undecodable := 0
	var groups []ContactGroupSummary
	for index, book := range books {
		if remainingCards == 0 || remainingBytes == 0 {
			truncated = true
			break
		}
		requestLimit := remainingCards + 1
		objects, overflow, used, err := c.scanReport(ctx, book, searchQuery(SearchOptions{}, requestLimit), requestLimit, remainingBytes)
		if err != nil {
			return ContactGroupList{}, err
		}
		remainingBytes -= used
		complete := len(objects)
		if complete > remainingCards {
			complete = remainingCards
		}
		for _, object := range objects[:complete] {
			remainingCards--
			if object.undecodable {
				undecodable++
				continue
			}
			if !cardIsGroup(object.card) {
				continue
			}
			groups = append(groups, ContactGroupSummary{
				AddressBook: book.public.Identifier,
				UID:         truncateUTF8(object.card.Value(vcard.FieldUID), maxUIDBytes),
				ETag:        readableETag(object.etag),
				Name:        groupName(newCardView(object.card, object.raw)),
				MemberCount: len(groupMemberUIDs(object.card)),
			})
		}
		if overflow || len(objects) > complete || remainingCards == 0 && index < len(books)-1 {
			truncated = true
			break
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		left := normalizeForSort(groups[i].Name)
		right := normalizeForSort(groups[j].Name)
		if left != right {
			return left < right
		}
		if groups[i].UID != groups[j].UID {
			return groups[i].UID < groups[j].UID
		}
		return groups[i].AddressBook < groups[j].AddressBook
	})
	if len(groups) > maxGroups {
		groups = groups[:maxGroups]
		truncated = true
	}
	return ContactGroupList{Count: len(groups), Groups: groups, Truncated: truncated, UndecodableCards: undecodable}, nil
}

// GetContactGroup returns one group with its members resolved to contacts. A
// member whose contact no longer exists is hidden and counted.
func (c *Client) GetContactGroup(ctx context.Context, addressBook, uid string) (*ContactGroup, error) {
	if err := validateUID(uid); err != nil {
		return nil, err
	}
	book, err := c.book(ctx, addressBook)
	if err != nil {
		return nil, err
	}
	object, err := c.findByUID(ctx, book, uid)
	if err != nil {
		return nil, err
	}
	if !cardIsGroup(object.card) {
		return nil, validationError("the contact is not a group")
	}
	memberUIDs := groupMemberUIDs(object.card)
	group := &ContactGroup{
		AddressBook: addressBook,
		UID:         uid,
		ETag:        readableETag(object.etag),
		Name:        groupName(newCardView(object.card, object.raw)),
		MemberCount: len(memberUIDs),
		Members:     []GroupMember{},
	}
	resolveLimit := memberUIDs
	if len(resolveLimit) > maxGroupMembers {
		resolveLimit = resolveLimit[:maxGroupMembers]
		group.Truncated = true
	}
	names, err := c.resolveContactNames(ctx, book, resolveLimit)
	if err != nil {
		return nil, err
	}
	for _, memberUID := range resolveLimit {
		name, ok := names[memberUID]
		if !ok {
			continue
		}
		group.Members = append(group.Members, GroupMember{UID: memberUID, DisplayName: name})
	}
	group.DanglingMembers = len(memberUIDs) - len(group.Members)
	if !resultFits(group) {
		return nil, newError(CodePayloadTooLarge, 0, "group detail exceeds the result limit")
	}
	return group, nil
}

// validateGroupName accepts one group display name.
func validateGroupName(name string) error {
	return validateSingleLine("name", name, maxDisplayNameBytes, true)
}

// validateMemberUIDs bounds and validates a caller member UID list.
func validateMemberUIDs(field string, uids []string) error {
	if len(uids) > maxGroupMembers {
		return validationError(field + " exceeds its item limit")
	}
	for _, uid := range uids {
		if err := validateUID(uid); err != nil {
			return validationError(field + " must contain non-empty UIDs of at most 255 bytes")
		}
	}
	return nil
}

// uniqueUIDs returns the caller order without repeated UIDs. A repeated member
// is one membership, so a duplicate is idempotent rather than an error.
func uniqueUIDs(uids []string) []string {
	if len(uids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(uids))
	unique := make([]string, 0, len(uids))
	for _, uid := range uids {
		if seen[uid] {
			continue
		}
		seen[uid] = true
		unique = append(unique, uid)
	}
	return unique
}

// renderGroupCard builds a vCard 3.0 group card and keeps any unmodeled
// property of the previous card byte for byte.
func renderGroupCard(uid, name string, members []string, preserved []rawProperty) ([]byte, error) {
	var output bytes.Buffer
	output.WriteString("BEGIN:VCARD\r\nVERSION:3.0\r\nPRODID:-//icloud-mcp//Contacts//EN\r\n")
	output.WriteString("UID:" + escapeTextValue(uid) + "\r\n")
	output.WriteString("FN:" + escapeTextValue(name) + "\r\n")
	output.WriteString("N:" + escapeStructuredComponents([]string{name, "", "", "", ""}) + "\r\n")
	output.WriteString(appleGroupField + ":group\r\n")
	for _, member := range members {
		output.WriteString(appleMemberField + ":" + groupMemberValue(member) + "\r\n")
	}
	for _, property := range preserved {
		output.Write(property.raw)
	}
	output.WriteString("END:VCARD\r\n")
	encoded := output.Bytes()
	if written, version, _, err := decodeRawCard(encoded); err != nil {
		return nil, err
	} else if version != "3.0" {
		return nil, validationError("only vCard 3.0 group cards can be written")
	} else if err := requireFormattedName(written); err != nil {
		return nil, err
	}
	return append([]byte(nil), encoded...), nil
}

// groupPreservedProperties returns the raw properties a group rewrite keeps.
func groupPreservedProperties(raw *rawCard) []rawProperty {
	if raw == nil {
		return nil
	}
	modeled := map[string]bool{
		"BEGIN": true, "END": true, vcard.FieldVersion: true, vcard.FieldProductID: true,
		vcard.FieldUID: true, vcard.FieldFormattedName: true, vcard.FieldName: true,
		appleGroupField: true, appleMemberField: true,
	}
	var preserved []rawProperty
	for _, property := range raw.properties {
		if !modeled[property.name] {
			preserved = append(preserved, property)
		}
	}
	return preserved
}

// CreateContactGroup writes one group card with If-None-Match. Every member UID
// must resolve to an existing contact in the same address book.
func (c *Client) CreateContactGroup(ctx context.Context, input *CreateContactGroupInput) (CreateContactGroupResult, error) {
	if input == nil {
		return CreateContactGroupResult{}, validationError("group cannot be nil")
	}
	if err := validateAddressBookID(input.AddressBook); err != nil {
		return CreateContactGroupResult{}, err
	}
	if err := validateGroupName(input.Name); err != nil {
		return CreateContactGroupResult{}, err
	}
	if err := validateMemberUIDs("member_uids", input.MemberUIDs); err != nil {
		return CreateContactGroupResult{}, err
	}
	if input.ClientUID != "" {
		if err := validateUID(input.ClientUID); err != nil {
			return CreateContactGroupResult{}, validationError("client_uid must be a non-empty single line of at most 255 bytes")
		}
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return CreateContactGroupResult{}, err
	}
	if book.public.WriteVersion != "3.0" {
		return CreateContactGroupResult{}, validationError("the address book does not advertise vCard 3.0 writes")
	}
	input.MemberUIDs = uniqueUIDs(input.MemberUIDs)
	if err := c.requireMembers(ctx, book, input.MemberUIDs, "member_uids"); err != nil {
		return CreateContactGroupResult{}, err
	}
	uid := input.ClientUID
	if uid == "" {
		uid, err = uuidV4()
		if err != nil {
			return CreateContactGroupResult{}, err
		}
	}
	resourceName := ""
	if input.ClientUID != "" {
		resourceName = deterministicContactResourceName(input.ClientUID)
	} else {
		resourceID, idErr := uuidV4()
		if idErr != nil {
			return CreateContactGroupResult{}, idErr
		}
		resourceName = resourceID + ".vcf"
	}
	target := childResourceURL(book.url, resourceName)
	if err := c.validateURL(target); err != nil {
		return CreateContactGroupResult{}, err
	}
	encoded, err := renderGroupCard(uid, input.Name, input.MemberUIDs, nil)
	if err != nil {
		return CreateContactGroupResult{}, err
	}
	if limit := groupCardLimit(book); int64(len(encoded)) > limit {
		return CreateContactGroupResult{}, newError(CodePayloadTooLarge, 0, "the encoded group exceeds its resource limit")
	}
	header := make(http.Header)
	header.Set("Content-Type", "text/vcard; charset=utf-8")
	header.Set("If-None-Match", "*")
	response, err := c.doDAV(ctx, http.MethodPut, target, header, encoded, maxErrorBodyBytes, book.url)
	if err != nil {
		return CreateContactGroupResult{}, err
	}
	if response.Status/100 != 2 {
		return CreateContactGroupResult{}, classifyDAVError(response, true)
	}
	result := CreateContactGroupResult{AddressBook: input.AddressBook, UID: uid}
	createdURL := target
	if location := response.Header.Get("Location"); location != "" {
		resolved, resolveErr := resolveAndValidate(c, response.URL, location)
		if resolveErr != nil || !urlWithin(resolved, book.url, false) {
			result.ResultIncomplete = true
			result.Warning = "group was created, but its normalized resource location was invalid"
			return result, nil
		}
		createdURL = resolved
	}
	created, getErr := c.getObject(ctx, book, createdURL, uid)
	if getErr != nil {
		result.ResultIncomplete = true
		result.Warning = "group was created, but normalized metadata could not be read"
		return result, nil
	}
	result.ETag = readableETag(created.etag)
	return result, nil
}

// groupCardLimit is the encoded size the server accepts for one group card.
func groupCardLimit(book bookRecord) int64 {
	limit := int64(maxCardBytes)
	if book.public.MaxResourceSize > 0 && book.public.MaxResourceSize < limit {
		limit = book.public.MaxResourceSize
	}
	return limit
}

// UpdateContactGroup renames a group or changes its membership with a strong
// conditional PUT on the group card only.
func (c *Client) UpdateContactGroup(ctx context.Context, input *UpdateContactGroupInput) (UpdateContactGroupResult, error) {
	if input == nil {
		return UpdateContactGroupResult{}, validationError("group update cannot be nil")
	}
	if err := validateAddressBookID(input.AddressBook); err != nil {
		return UpdateContactGroupResult{}, err
	}
	if err := validateUID(input.UID); err != nil {
		return UpdateContactGroupResult{}, err
	}
	callerETag, err := normalizeCallerETag(input.ETag)
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	if input.Name != nil {
		if err := validateGroupName(*input.Name); err != nil {
			return UpdateContactGroupResult{}, err
		}
	}
	if err := validateMemberUIDs("add_members", input.AddMembers); err != nil {
		return UpdateContactGroupResult{}, err
	}
	if err := validateMemberUIDs("remove_members", input.RemoveMembers); err != nil {
		return UpdateContactGroupResult{}, err
	}
	unchanged := input.Name == nil && len(uniqueUIDs(input.AddMembers)) == 0 && len(uniqueUIDs(input.RemoveMembers)) == 0
	for _, added := range uniqueUIDs(input.AddMembers) {
		for _, removed := range uniqueUIDs(input.RemoveMembers) {
			if added == removed {
				return UpdateContactGroupResult{}, validationError("add_members and remove_members cannot name the same UID")
			}
		}
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	object, err := c.findByUID(ctx, book, input.UID)
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	if !cardIsGroup(object.card) {
		return UpdateContactGroupResult{}, validationError("the contact is not a group")
	}
	if object.version != "3.0" {
		return UpdateContactGroupResult{}, validationError("vCard 4.0 groups are read-only")
	}
	serverETag, err := validateServerETag(object.etag)
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	if unchanged {
		return UpdateContactGroupResult{
			AddressBook: book.public.Identifier,
			UID:         input.UID,
			ETag:        serverETag,
			MemberCount: len(groupMemberUIDs(object.card)),
			Warning:     "no field changed, so no write was sent",
		}, nil
	}
	input.AddMembers = uniqueUIDs(input.AddMembers)
	input.RemoveMembers = uniqueUIDs(input.RemoveMembers)
	if err := c.requireMembers(ctx, book, input.AddMembers, "add_members"); err != nil {
		return UpdateContactGroupResult{}, err
	}
	view := newCardView(object.card, object.raw)
	name := groupName(view)
	if preferredFormattedName(object.card) == "" {
		// A write stores a name from N or ORG only, never an email or a phone.
		// renderGroupCard refuses a blank one.
		name = truncateUTF8(patchedFallbackName(view, ContactPatch{}), maxDisplayNameBytes)
	}
	if input.Name != nil {
		name = *input.Name
	}
	members := groupMemberUIDs(object.card)
	removed := make(map[string]bool, len(input.RemoveMembers))
	for _, uid := range input.RemoveMembers {
		removed[uid] = true
	}
	kept := make([]string, 0, len(members)+len(input.AddMembers))
	for _, uid := range members {
		if !removed[uid] {
			kept = append(kept, uid)
		}
	}
	present := make(map[string]bool, len(kept)+len(input.AddMembers))
	for _, uid := range kept {
		present[uid] = true
	}
	for _, uid := range input.AddMembers {
		if present[uid] {
			continue
		}
		present[uid] = true
		kept = append(kept, uid)
	}
	if len(kept) > maxGroupMembers {
		return UpdateContactGroupResult{}, newError(CodePayloadTooLarge, 0, "the group would exceed its member limit")
	}
	encoded, err := renderGroupCard(input.UID, name, kept, groupPreservedProperties(object.raw))
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	if int64(len(encoded)) > groupCardLimit(book) {
		return UpdateContactGroupResult{}, newError(CodePayloadTooLarge, 0, "the encoded group exceeds its resource limit")
	}
	if callerETag == "" {
		callerETag = serverETag
	}
	header := make(http.Header)
	header.Set("Content-Type", "text/vcard; charset=utf-8")
	header.Set("If-Match", callerETag)
	response, err := c.doDAV(ctx, http.MethodPut, object.url, header, encoded, maxErrorBodyBytes, book.url)
	if err != nil {
		return UpdateContactGroupResult{}, err
	}
	if response.Status/100 != 2 {
		return UpdateContactGroupResult{}, classifyDAVError(response, false)
	}
	result := UpdateContactGroupResult{AddressBook: input.AddressBook, UID: input.UID, MemberCount: len(kept)}
	updated, getErr := c.getObject(ctx, book, object.url, input.UID)
	if getErr != nil {
		result.ResultIncomplete = true
		result.Warning = "group was updated, but normalized metadata could not be read"
		return result, nil
	}
	result.ETag = readableETag(updated.etag)
	return result, nil
}

// DeleteContactGroup deletes the group card only. It never deletes a member.
func (c *Client) DeleteContactGroup(ctx context.Context, input *DeleteContactGroupInput) (DeleteContactGroupResult, error) {
	if input == nil {
		return DeleteContactGroupResult{}, validationError("group delete cannot be nil")
	}
	if err := validateAddressBookID(input.AddressBook); err != nil {
		return DeleteContactGroupResult{}, err
	}
	if err := validateUID(input.UID); err != nil {
		return DeleteContactGroupResult{}, err
	}
	callerETag, err := normalizeCallerETag(input.ETag)
	if err != nil {
		return DeleteContactGroupResult{}, err
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return DeleteContactGroupResult{}, err
	}
	object, err := c.findByUID(ctx, book, input.UID)
	if err != nil {
		return DeleteContactGroupResult{}, err
	}
	if !cardIsGroup(object.card) {
		return DeleteContactGroupResult{}, validationError("the contact is not a group")
	}
	serverETag, err := validateServerETag(object.etag)
	if err != nil {
		return DeleteContactGroupResult{}, err
	}
	if input.DryRun {
		if callerETag != "" && callerETag != serverETag {
			return DeleteContactGroupResult{}, newError(CodeConcurrentModification, http.StatusPreconditionFailed, "the group changed since it was read")
		}
		return DeleteContactGroupResult{AddressBook: input.AddressBook, UID: input.UID, DryRun: true, WouldDelete: true}, nil
	}
	if callerETag == "" {
		callerETag = serverETag
	}
	header := make(http.Header)
	header.Set("If-Match", callerETag)
	response, err := c.doDAV(ctx, http.MethodDelete, object.url, header, nil, maxErrorBodyBytes, book.url)
	if err != nil {
		return DeleteContactGroupResult{}, err
	}
	if response.Status/100 != 2 {
		return DeleteContactGroupResult{}, classifyDAVError(response, false)
	}
	return DeleteContactGroupResult{AddressBook: input.AddressBook, UID: input.UID}, nil
}
