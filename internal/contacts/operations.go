package contacts

import (
	"context"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-vcard"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

type addressObject struct {
	url     *url.URL
	card    vcard.Card
	raw     *rawCard
	version string
	etag    string
	// undecodable marks a card that did not decode. card and raw are nil. Only
	// a scan report returns it.
	undecodable bool
}

// nameWord returns the longest word of a query when it differs from the query.
// N holds "Family;Given", so a full name does not match it as one text, and FN
// can be blank. This word selects those cards on the server, and contactMatches
// then compares the complete query.
func nameWord(query string) string {
	longest := ""
	for _, word := range strings.Fields(query) {
		if utf8.RuneCountInString(word) > utf8.RuneCountInString(longest) {
			longest = word
		}
	}
	if longest == query {
		return ""
	}
	return longest
}

func searchQuery(opts SearchOptions, limit int) string {
	var filter string
	switch {
	case opts.Query != "":
		var matches strings.Builder
		for _, property := range []string{"FN", "N", "EMAIL", "TEL", "ORG"} {
			matches.WriteString(textMatch(property, opts.Query))
		}
		filter = `<C:filter test="anyof">` + matches.String() + `</C:filter>`
	case opts.Email != "":
		filter = `<C:filter>` + textMatch("EMAIL", opts.Email) + `</C:filter>`
	default:
		filter = `<C:filter><C:prop-filter name="VERSION"/></C:filter>`
	}
	return addressbookQuery(filter, limit)
}

// nameWordQuery selects the cards that hold one word in N.
func nameWordQuery(word string, limit int) string {
	return addressbookQuery(`<C:filter>`+textMatch("N", word)+`</C:filter>`, limit)
}

func textMatch(property, value string) string {
	return `<C:prop-filter name="` + property + `"><C:text-match collation="i;unicode-casemap" match-type="contains">` +
		xmlEscape(value) + `</C:text-match></C:prop-filter>`
}

func addressbookQuery(filter string, limit int) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` +
		`<D:prop><D:getetag/><C:address-data/></D:prop>` + filter +
		`<C:limit><C:nresults>` + strconv.Itoa(limit) + `</C:nresults></C:limit>` +
		`</C:addressbook-query>`
}

func uidQuery(uid string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>` +
		`<C:addressbook-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:carddav">` +
		`<D:prop><D:getetag/><C:address-data/></D:prop>` +
		`<C:filter><C:prop-filter name="UID"><C:text-match collation="i;unicode-casemap" match-type="equals">` +
		xmlEscape(uid) + `</C:text-match></C:prop-filter></C:filter>` +
		`<C:limit><C:nresults>64</C:nresults></C:limit>` +
		`</C:addressbook-query>`
}

func xmlEscape(value string) string {
	var builder strings.Builder
	_ = xml.EscapeText(&builder, []byte(value))
	return builder.String()
}

// report reads the cards of one exact UID query. It fails on a card that does
// not decode, because the caller must not act on an incomplete answer.
func (c *Client) report(ctx context.Context, book bookRecord, body string, rowLimit int, byteCap int64) ([]addressObject, bool, int64, error) {
	return c.reportCards(ctx, book, body, rowLimit, byteCap, false)
}

// scanReport reads the cards of a search or a list. It marks a card that does
// not decode instead of failing, so one bad card does not hide the others. The
// marked card stays in the result, so it uses the scan budget of the caller.
func (c *Client) scanReport(ctx context.Context, book bookRecord, body string, rowLimit int, byteCap int64) ([]addressObject, bool, int64, error) {
	return c.reportCards(ctx, book, body, rowLimit, byteCap, true)
}

func (c *Client) reportCards(ctx context.Context, book bookRecord, body string, rowLimit int, byteCap int64, markUndecodable bool) ([]addressObject, bool, int64, error) {
	header := make(http.Header)
	header.Set("Content-Type", `application/xml; charset="utf-8"`)
	header.Set("Depth", "1")
	response, err := c.doDAV(ctx, "REPORT", book.url, header, []byte(body), byteCap, book.url)
	if err != nil {
		return nil, false, 0, err
	}
	if response.Status != http.StatusMultiStatus {
		return nil, false, int64(len(response.Body)), classifyDAVError(response, false)
	}
	rows, overflow, err := decodeMultiStatus(response.Body, rowLimit)
	if err != nil {
		return nil, false, int64(len(response.Body)), err
	}
	objects := make([]addressObject, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Href) == "" {
			return nil, false, int64(len(response.Body)), newError(CodeProtocolError, 0, "Contacts REPORT returned a resource without an href")
		}
		if status := strings.TrimSpace(row.Status); status != "" && !statusIsOK(status) {
			return nil, false, int64(len(response.Body)), newError(CodePartialFailure, 0, "Contacts REPORT returned an incomplete resource result")
		}
		prop := successfulProp(row)
		if prop == nil || !prop.AddressData.Present || strings.TrimSpace(prop.AddressData.Value) == "" {
			return nil, false, int64(len(response.Body)), newError(CodePartialFailure, 0, "Contacts REPORT returned an incomplete resource result")
		}
		resourceURL, resolveErr := resolveAndValidate(c, response.URL, row.Href)
		if resolveErr != nil {
			return nil, false, int64(len(response.Body)), resolveErr
		}
		if !urlWithin(resourceURL, book.url, false) {
			return nil, false, int64(len(response.Body)), newError(CodeProtocolError, 0, "Contacts REPORT returned a resource outside its address book")
		}
		card, version, raw, decodeErr := decodeRawCard([]byte(prop.AddressData.Value))
		if decodeErr != nil && !markUndecodable {
			return nil, false, int64(len(response.Body)), decodeErr
		}
		etag, etagErr := strongETagFromResponse(row)
		if etagErr != nil {
			return nil, false, int64(len(response.Body)), newError(CodeProtocolError, response.Status, "Contacts REPORT response has an invalid ETag")
		}
		objects = append(objects, addressObject{url: resourceURL, card: card, raw: raw, version: version, etag: etag, undecodable: decodeErr != nil})
	}
	return objects, overflow, int64(len(response.Body)), nil
}

// SearchContacts queries every selected book within the 2,000-card and 32 MiB
// aggregate scan bounds, then applies deterministic local filters.
func (c *Client) SearchContacts(ctx context.Context, opts SearchOptions) (SearchResult, error) {
	if err := validateSearchOptions(&opts); err != nil {
		return SearchResult{}, err
	}
	identifiers := opts.AddressBooks
	if opts.AddressBook != "" {
		identifiers = []string{opts.AddressBook}
	}
	var books []bookRecord
	for _, identifier := range identifiers {
		book, err := c.book(ctx, identifier)
		if err != nil {
			return SearchResult{}, err
		}
		books = append(books, book)
	}
	if identifiers == nil {
		if err := c.discover(ctx); err != nil {
			return SearchResult{}, err
		}
		books = append([]bookRecord(nil), c.state.books...)
	}
	return c.searchBooks(ctx, books, opts, maxCardsScanned, int64(maxReportBytes))
}

// bookScan holds the shared budget and the results of one search.
type bookScan struct {
	opts           SearchOptions
	remainingCards int
	remainingBytes int64
	// seen holds the cards of each book that an earlier query returned.
	seen         map[string]map[string]bool
	matches      []ContactSummary
	undecodable  int
	limitReached bool
}

// scanBooks sends one query to each book and keeps the cards that match the
// local filters. It stops and sets limitReached when the budget excludes a card
// or a book. A card uses the card budget once, also when a second query returns
// it again. Every response uses the byte budget.
func (c *Client) scanBooks(ctx context.Context, books []bookRecord, scan *bookScan, query func(limit int) string) error {
	for _, book := range books {
		seen, again := scan.seen[book.url.String()]
		if scan.remainingBytes == 0 || scan.remainingCards == 0 && !again {
			scan.limitReached = true
			return nil
		}
		if !again {
			seen = make(map[string]bool)
			scan.seen[book.url.String()] = seen
		}
		requestLimit := len(seen) + scan.remainingCards + 1
		objects, overflow, used, err := c.scanReport(ctx, book, query(requestLimit), requestLimit, scan.remainingBytes)
		if err != nil {
			return err
		}
		scan.remainingBytes -= used
		for _, object := range objects {
			if seen[object.url.String()] {
				continue
			}
			if scan.remainingCards == 0 {
				overflow = true
				break
			}
			scan.remainingCards--
			seen[object.url.String()] = true
			if object.undecodable {
				scan.undecodable++
				continue
			}
			matched, omittedMatch := contactMatches(object.card, object.raw, scan.opts)
			if matched {
				summary := cardSummary(newCardView(object.card, object.raw), book.public.Identifier, object.etag)
				summary.MatchedFieldOmitted = omittedMatch
				scan.matches = append(scan.matches, summary)
			}
		}
		if overflow {
			scan.limitReached = true
			return nil
		}
	}
	return nil
}

// halfOfTheTimeLeft bounds an optional read, so the caller can still return the
// result that it has before its own deadline.
func halfOfTheTimeLeft(ctx context.Context) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Until(deadline)/2)
}

func (c *Client) searchBooks(ctx context.Context, books []bookRecord, opts SearchOptions, cards int, bytes int64) (SearchResult, error) {
	scan := &bookScan{opts: opts, remainingCards: cards, remainingBytes: bytes, seen: make(map[string]map[string]bool)}
	err := c.scanBooks(ctx, books, scan, func(limit int) string { return searchQuery(opts, limit) })
	if err != nil {
		return SearchResult{}, err
	}
	if word := nameWord(opts.Query); word != "" && !scan.limitReached {
		// The complete query ran first in every book, and its result is valid.
		// This addition can only use the budget and half of the time that are
		// left. Its failure never discards that result, and the flag reports it.
		wordCtx, cancel := halfOfTheTimeLeft(ctx)
		err := c.scanBooks(wordCtx, books, scan, func(limit int) string { return nameWordQuery(word, limit) })
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return SearchResult{}, err
			}
			scan.limitReached = true
		}
	}
	matches := scan.matches

	sort.Slice(matches, func(i, j int) bool {
		left := normalizeForSort(matches[i].DisplayName)
		right := normalizeForSort(matches[j].DisplayName)
		if left != right {
			return left < right
		}
		if matches[i].UID != matches[j].UID {
			return matches[i].UID < matches[j].UID
		}
		return matches[i].AddressBook < matches[j].AddressBook
	})
	result := SearchResult{
		ScanLimitReached: scan.limitReached,
		UndecodableCards: scan.undecodable,
		Truncated:        !opts.PageAll && len(matches) > opts.Limit,
		ScannedCards:     cards - scan.remainingCards,
		UsedBytes:        bytes - scan.remainingBytes,
	}
	count := len(matches)
	if !opts.PageAll && count > opts.Limit {
		count = opts.Limit
	}
	for _, summary := range matches[:count] {
		result.Contacts = append(result.Contacts, summary)
		if !opts.PageAll && !resultFits(result) {
			result.Contacts = result.Contacts[:len(result.Contacts)-1]
			result.Truncated = true
			break
		}
	}
	return result, nil
}

// collationFold implements RFC 5051 i;unicode-casemap preparation:
// per-code-point Unicode titlecase, then recursive compatibility decomposition.
func collationFold(value string) string {
	titlecase := cases.Title(language.Und, cases.NoLower)
	var prepared strings.Builder
	prepared.Grow(len(value))
	for _, r := range value {
		// Full per-code-point titlecase (final sigma and ligatures expand),
		// then a case-insensitive comparison, then compatibility decomposition.
		prepared.WriteString(strings.ToLower(titlecase.String(string(r))))
	}
	return norm.NFKD.String(prepared.String())
}

func contactMatches(card vcard.Card, raw *rawCard, opts SearchOptions) (matched, omittedFieldMatch bool) {
	if !opts.IncludeGroups && cardIsGroup(card) {
		return false, false
	}
	view := newCardView(card, raw)
	if opts.Query != "" {
		needle := collationFold(opts.Query)
		fields := view.card.Values(vcard.FieldFormattedName)
		if preferredFormattedName(card) == "" {
			fields = append(fields, displayName(view))
		}
		for _, rawName := range view.values(vcard.FieldName) {
			fields = append(fields, searchableText(rawName))
		}
		for _, rawOrganization := range view.values(vcard.FieldOrganization) {
			fields = append(fields, searchableText(rawOrganization))
		}
		fields = append(fields, card.Values(vcard.FieldEmail)...)
		fields = append(fields, card.Values(vcard.FieldTelephone)...)
		matched := false
		for _, value := range fields {
			if strings.Contains(collationFold(value), needle) {
				matched = true
				break
			}
		}
		if !matched {
			return false, false
		}
	}
	if opts.Email != "" {
		needle := collationFold(opts.Email)
		values := card.Values(vcard.FieldEmail)
		matchIndex := -1
		for index, value := range values {
			if strings.Contains(collationFold(value), needle) {
				matchIndex = index
				break
			}
		}
		if matchIndex < 0 {
			return false, false
		}
		if matchIndex >= maxEmails {
			omittedFieldMatch = true
		}
	}
	if opts.Phone != "" {
		needle := normalizePhone(opts.Phone)
		values := card.Values(vcard.FieldTelephone)
		matchIndex := -1
		for index, value := range values {
			if strings.Contains(normalizePhone(value), needle) {
				matchIndex = index
				break
			}
		}
		if matchIndex < 0 {
			return false, false
		}
		if matchIndex >= maxPhones {
			omittedFieldMatch = true
		}
	}
	return true, omittedFieldMatch
}

func (c *Client) findByUID(ctx context.Context, book bookRecord, uid string) (*addressObject, error) {
	objects, overflow, _, err := c.report(ctx, book, uidQuery(uid), 65, maxReportBytes)
	if err != nil {
		return nil, err
	}
	// The mandatory i;unicode-casemap collation can match UIDs that differ only
	// by case. Select the single byte-exact UID; never guess.
	var exact []addressObject
	for _, object := range objects {
		if object.card.Value(vcard.FieldUID) == uid {
			exact = append(exact, object)
		}
	}
	switch {
	case len(exact) == 1:
		return c.getObject(ctx, book, exact[0].url, uid)
	case len(exact) > 1:
		return nil, newError(CodeProtocolError, 0, "UID lookup returned more than one contact with the same UID")
	case overflow:
		return nil, newError(CodePartialFailure, 0, "UID lookup was truncated before an exact UID match")
	case len(objects) > 0:
		// The server returned casefold-equivalent UIDs but not the exact one.
		// A conforming server may have truncated the result set, so this is
		// not proof that the exact UID is absent. Fail closed without
		// selecting an arbitrary casefold match.
		return nil, newError(CodePartialFailure, 0, "UID lookup could not prove whether the exact UID exists")
	default:
		return nil, newError(CodeNotFound, http.StatusNotFound, "contact UID was not found in the address book")
	}
}

func (c *Client) getObject(ctx context.Context, book bookRecord, target *url.URL, expectedUID string) (*addressObject, error) {
	if !urlWithin(target, book.url, false) {
		return nil, newError(CodeProtocolError, 0, "contact resource is outside its address book")
	}
	header := make(http.Header)
	header.Set("Accept", "text/vcard")
	response, err := c.doDAV(ctx, http.MethodGet, target, header, nil, maxCardBytes, book.url)
	if err != nil {
		return nil, err
	}
	if response.Status/100 != 2 {
		return nil, classifyDAVError(response, false)
	}
	if !urlWithin(response.URL, book.url, false) {
		return nil, newError(CodeProtocolError, 0, "contact GET resolved outside its address book")
	}
	mediaType, _, mediaErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mediaErr != nil || !acceptableVCardContentType(mediaType) {
		return nil, newError(CodeProtocolError, 0, "contact GET returned an invalid Content-Type")
	}
	card, version, raw, err := decodeRawCard(response.Body)
	if err != nil {
		return nil, err
	}
	if card.Value(vcard.FieldUID) != expectedUID {
		return nil, newError(CodeProtocolError, 0, "contact GET returned a different UID")
	}
	etag, etagErr := strongETagFromHeader(response.Header)
	if etagErr != nil {
		return nil, newError(CodeProtocolError, response.Status, "contact GET returned an invalid ETag")
	}
	return &addressObject{url: cloneURL(response.URL), card: card, raw: raw, version: version, etag: etag}, nil
}

// acceptableVCardContentType reports whether a CardDAV GET Content-Type is a
// known vCard media type. iCloud production responses often use text/plain
// with a vCard body; the body is still validated by decodeRawCard.
func acceptableVCardContentType(mediaType string) bool {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "text/vcard", "text/x-vcard", "text/directory", "text/plain":
		return true
	default:
		return false
	}
}

// GetContact returns one modeled contact after UID query and full GET.
func (c *Client) GetContact(ctx context.Context, addressBook, uid string) (*Contact, error) {
	detail, _, err := c.GetContactWithPhoto(ctx, addressBook, uid)
	return detail, err
}

// GetContactWithPhoto returns one modeled contact and its inline photo when the
// card carries the image within MaxPhotoBytes. iCloud stores a written photo as
// a remote URI reference, so a real card usually returns no image and reports
// photo.reference "remote".
func (c *Client) GetContactWithPhoto(ctx context.Context, addressBook, uid string) (*Contact, *PhotoImage, error) {
	if err := validateUID(uid); err != nil {
		return nil, nil, err
	}
	book, err := c.book(ctx, addressBook)
	if err != nil {
		return nil, nil, err
	}
	object, err := c.findByUID(ctx, book, uid)
	if err != nil {
		return nil, nil, err
	}
	detail := cardDetail(newCardView(object.card, object.raw), object.version, addressBook, object.etag)
	if !resultFits(detail) {
		return nil, nil, newError(CodePayloadTooLarge, 0, "contact detail exceeds the result limit")
	}
	photo, data := decodeInlinePhoto(firstField(object.card, vcard.FieldPhoto))
	if photo == nil || data == nil || len(data) > MaxPhotoBytes || photo.MIMEType == "" {
		return detail, nil, nil
	}
	return detail, &PhotoImage{MIMEType: photo.MIMEType, Data: data}, nil
}

// CreateContact writes vCard 3.0 with If-None-Match and re-GETs normalization.
func (c *Client) CreateContact(ctx context.Context, input *CreateContactInput) (CreateResult, error) {
	if err := validateCreate(input); err != nil {
		return CreateResult{}, err
	}
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return CreateResult{}, err
	}
	if book.public.WriteVersion != "3.0" {
		return CreateResult{}, validationError("the address book does not advertise vCard 3.0 writes")
	}
	uid := input.ClientUID
	if uid == "" {
		uid, err = uuidV4()
		if err != nil {
			return CreateResult{}, err
		}
	}
	// A supplied client UID uses a deterministic resource name, so a retry
	// after a lost acknowledgement targets the same href and If-None-Match
	// protects the logical identity even when the server does not enforce
	// CARDDAV:no-uid-conflict across random paths.
	resourceName := ""
	if input.ClientUID != "" {
		resourceName = deterministicContactResourceName(input.ClientUID)
	} else {
		resourceID, idErr := uuidV4()
		if idErr != nil {
			return CreateResult{}, idErr
		}
		resourceName = resourceID + ".vcf"
	}
	target := childResourceURL(book.url, resourceName)
	if err := c.validateURL(target); err != nil {
		return CreateResult{}, err
	}
	encoded, err := encodeNewCard(input, uid, book.public.MaxResourceSize)
	if err != nil {
		return CreateResult{}, err
	}
	if input.ClientUID != "" {
		existing, lookupErr := c.findByUID(ctx, book, uid)
		if lookupErr == nil {
			createdCard, createdVersion, createdRaw, decodeErr := decodeRawCard(encoded)
			if decodeErr != nil {
				return CreateResult{}, decodeErr
			}
			if contactContentFingerprint(existing) != contactFingerprint(newCardView(createdCard, createdRaw), createdVersion) {
				return CreateResult{}, newError(CodeConflict, http.StatusConflict, "a contact with this UID already exists with different content")
			}
			return CreateResult{AddressBook: input.AddressBook, UID: uid, ETag: readableETag(existing.etag), Reconciled: true}, nil
		}
		if typed := AsError(lookupErr); typed == nil || typed.Code != CodeNotFound {
			return CreateResult{}, lookupErr
		}
	}
	header := make(http.Header)
	header.Set("Content-Type", "text/vcard; charset=utf-8")
	header.Set("If-None-Match", "*")
	response, err := c.doDAV(ctx, http.MethodPut, target, header, encoded, maxErrorBodyBytes, book.url)
	if err != nil {
		return CreateResult{}, err
	}
	if response.Status/100 != 2 {
		return CreateResult{}, classifyDAVError(response, true)
	}
	createdURL := target
	if location := response.Header.Get("Location"); location != "" {
		createdURL, err = resolveAndValidate(c, response.URL, location)
		if err != nil || !urlWithin(createdURL, book.url, false) {
			return CreateResult{AddressBook: input.AddressBook, UID: uid, ResultIncomplete: true, Warning: "contact was created, but its normalized resource location was invalid"}, nil
		}
	}
	result := CreateResult{AddressBook: input.AddressBook, UID: uid}
	created, getErr := c.getObject(ctx, book, createdURL, uid)
	if getErr != nil {
		result.ResultIncomplete = true
		result.Warning = "contact was created, but normalized metadata could not be read"
		return result, nil
	}
	result.ETag = readableETag(created.etag)
	return result, nil
}

// UpdateContact patches a full vCard 3.0 object and preserves unknown fields.
func (c *Client) UpdateContact(ctx context.Context, input *UpdateContactInput) (UpdateResult, error) {
	if err := validateUpdate(input); err != nil {
		return UpdateResult{}, err
	}
	callerETag, _ := normalizeCallerETag(input.ETag)
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return UpdateResult{}, err
	}
	object, err := c.findByUID(ctx, book, input.UID)
	if err != nil {
		return UpdateResult{}, err
	}
	serverETag, err := validateServerETag(object.etag)
	if err != nil {
		return UpdateResult{}, err
	}
	if object.version != "3.0" {
		return UpdateResult{}, validationError("vCard 4.0 contacts are read-only")
	}
	if cardIsGroup(object.card) {
		return UpdateResult{}, validationError("contact groups are read-only")
	}
	encoded, err := encodePatchedCard(object.raw, object.card, input.Patch, book.public.MaxResourceSize)
	if err != nil {
		return UpdateResult{}, err
	}
	if callerETag == "" {
		callerETag = serverETag
	}
	header := make(http.Header)
	header.Set("Content-Type", "text/vcard; charset=utf-8")
	header.Set("If-Match", callerETag)
	response, err := c.doDAV(ctx, http.MethodPut, object.url, header, encoded, maxErrorBodyBytes, book.url)
	if err != nil {
		return UpdateResult{}, err
	}
	if response.Status/100 != 2 {
		return UpdateResult{}, classifyDAVError(response, false)
	}
	result := UpdateResult{AddressBook: input.AddressBook, UID: input.UID}
	updated, getErr := c.getObject(ctx, book, object.url, input.UID)
	if getErr != nil {
		result.ResultIncomplete = true
		result.Warning = "contact was updated, but normalized metadata could not be read"
		return result, nil
	}
	result.ETag = readableETag(updated.etag)
	return result, nil
}

// DeleteContact performs a full GET and then a strong conditional DELETE.
func (c *Client) DeleteContact(ctx context.Context, input *DeleteContactInput) (DeleteResult, error) {
	if err := validateDelete(input); err != nil {
		return DeleteResult{}, err
	}
	callerETag, _ := normalizeCallerETag(input.ETag)
	book, err := c.book(ctx, input.AddressBook)
	if err != nil {
		return DeleteResult{}, err
	}
	object, err := c.findByUID(ctx, book, input.UID)
	if err != nil {
		return DeleteResult{}, err
	}
	if object.version == "4.0" || cardIsGroup(object.card) {
		return DeleteResult{}, validationError("this contact object is read-only")
	}
	result := DeleteResult{AddressBook: input.AddressBook, UID: input.UID, WouldDelete: true}
	serverETag, err := validateServerETag(object.etag)
	if err != nil {
		return DeleteResult{}, err
	}
	if input.DryRun {
		if callerETag != "" && callerETag != serverETag {
			return DeleteResult{}, newError(CodeConcurrentModification, http.StatusPreconditionFailed, "the contact changed since it was read")
		}
		result.DryRun = true
		return result, nil
	}
	if callerETag == "" {
		callerETag = serverETag
	}
	header := make(http.Header)
	header.Set("If-Match", callerETag)
	response, err := c.doDAV(ctx, http.MethodDelete, object.url, header, nil, maxErrorBodyBytes, book.url)
	if err != nil {
		return DeleteResult{}, err
	}
	if response.Status/100 != 2 {
		return DeleteResult{}, classifyDAVError(response, false)
	}
	return result, nil
}

func deterministicContactResourceName(uid string) string {
	sum := sha256.Sum256([]byte(uid))
	return fmt.Sprintf("%x.vcf", sum[:16])
}

func childResourceURL(collection *url.URL, name string) *url.URL {
	base := cloneURL(collection)
	basePath := strings.TrimSuffix(base.Path, "/")
	escapedBase := strings.TrimSuffix(base.EscapedPath(), "/")
	base.Path = basePath + "/"
	escapedBase += "/"
	if escapedBase != base.Path {
		base.RawPath = escapedBase
	} else {
		base.RawPath = ""
	}
	base.RawQuery = ""
	base.Fragment = ""
	return base.ResolveReference(&url.URL{Path: name})
}
