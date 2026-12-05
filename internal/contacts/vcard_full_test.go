package contacts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
)

// fullFieldCard mirrors the stored shape recorded on the test address book:
// labelled URLs, addresses, related names and dates, a social profile, an IMPP
// value, ORG with a department, the company flag and a photo.
func fullFieldCard() string {
	return "BEGIN:VCARD\r\n" +
		"VERSION:3.0\r\n" +
		"PRODID:-//icloud-mcp probe//carddav//EN\r\n" +
		"UID:full-field-card\r\n" +
		"FN:Full Field Card\r\n" +
		"N:Card;Full;Field;Dr.;PhD\r\n" +
		"NICKNAME:nick\r\n" +
		"ORG:Synthetic Org;Engineering\r\n" +
		"TITLE:Engineer\r\n" +
		"X-ABShowAs:COMPANY\r\n" +
		"NOTE:note line one\\nline two\r\n" +
		"BDAY:1970-01-02\r\n" +
		"item1.URL:https://example.invalid/home\r\n" +
		"item1.X-ABLabel:_$!<HomePage>!$_\r\n" +
		"item2.URL:https://example.invalid/work\r\n" +
		"item2.X-ABLabel:office\r\n" +
		"item3.ADR;TYPE=HOME:;;1 street;Paris;;75001;France\r\n" +
		"item3.X-ABLabel:_$!<Home>!$_\r\n" +
		"item4.X-ABRELATEDNAMES:Related Person\r\n" +
		"item4.X-ABLabel:_$!<Friend>!$_\r\n" +
		"item5.X-ABDATE;TYPE=anniversary:2015-06-20\r\n" +
		"item5.X-ABLabel:_$!<Anniversary>!$_\r\n" +
		"item6.X-SOCIALPROFILE;TYPE=twitter:https://twitter.example/synthetic\r\n" +
		"item6.X-ABLabel:twitter label\r\n" +
		"item7.IMPP;TYPE=work:xmpp:synthetic@example.invalid\r\n" +
		"item7.X-ABLabel:im label\r\n" +
		"EMAIL;TYPE=INTERNET,HOME:synthetic@example.invalid\r\n" +
		"TEL;TYPE=CELL:+33000000000\r\n" +
		"PHOTO;TYPE=PNG;VALUE=uri:https://gateway.icloud.com/contacts/x/ck/card/deadbeef\r\n" +
		"END:VCARD\r\n"
}

func TestFullFieldCardReportsLabelsAndValues(t *testing.T) {
	card, version, raw, err := decodeRawCard([]byte(fullFieldCard()))
	if err != nil {
		t.Fatalf("decodeRawCard() error = %v", err)
	}
	detail := cardDetail(newCardView(card, raw), version, "book", `"e"`)
	if detail.Organization != "Synthetic Org" || detail.Department != "Engineering" {
		t.Fatalf("organization/department = %q/%q", detail.Organization, detail.Department)
	}
	if detail.ShowAs != "company" {
		t.Fatalf("showAs = %q, want company", detail.ShowAs)
	}
	if len(detail.URLs) != 2 || detail.URLs[0].Label != "homePage" || detail.URLs[1].Label != "office" {
		t.Fatalf("urls = %#v", detail.URLs)
	}
	if len(detail.Addresses) != 1 || detail.Addresses[0].Label != "home" || detail.Addresses[0].Type != "home" {
		t.Fatalf("addresses = %#v", detail.Addresses)
	}
	if len(detail.RelatedNames) != 1 || detail.RelatedNames[0].Label != "friend" ||
		detail.RelatedNames[0].Value != "Related Person" {
		t.Fatalf("relatedNames = %#v", detail.RelatedNames)
	}
	if len(detail.OtherDates) != 1 || detail.OtherDates[0].Label != "anniversary" ||
		detail.OtherDates[0].Type != "anniversary" || detail.OtherDates[0].Date != "2015-06-20" {
		t.Fatalf("otherDates = %#v", detail.OtherDates)
	}
	if len(detail.SocialProfiles) != 1 || detail.SocialProfiles[0].Type != "twitter" ||
		detail.SocialProfiles[0].Label != "twitter label" {
		t.Fatalf("socialProfiles = %#v", detail.SocialProfiles)
	}
	if len(detail.IMPP) != 1 || detail.IMPP[0].Type != "work" || detail.IMPP[0].Label != "im label" ||
		detail.IMPP[0].Value != "xmpp:synthetic@example.invalid" {
		t.Fatalf("impp = %#v", detail.IMPP)
	}
	if detail.Photo == nil || detail.Photo.Reference != "remote" || detail.Photo.MIMEType != "image/png" {
		t.Fatalf("photo = %#v, want a remote reference with a media type", detail.Photo)
	}
	if detail.Photo.SizeBytes != 0 || detail.Photo.SHA256 != "" {
		t.Fatalf("remote photo reported local bytes: %#v", detail.Photo)
	}
	if detail.Notes != "note line one\nline two" {
		t.Fatalf("notes = %q", detail.Notes)
	}
}

func pngBytes(size int) []byte {
	data := make([]byte, size)
	copy(data, "\x89PNG\r\n\x1a\n")
	return data
}

func TestContactPhotoReturnsMetadataAndBytes(t *testing.T) {
	data := pngBytes(2048)
	card := v3Card("photo-card", "Photo Card", "PHOTO;ENCODING=b;TYPE=PNG:"+base64.StdEncoding.EncodeToString(data))
	fixture := &crudFixture{card: card, href: "/home/book/photo.vcf", etag: `"p1"`}
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	detail, image, err := client.GetContactWithPhoto(context.Background(), book.Identifier, "photo-card")
	if err != nil {
		t.Fatalf("GetContactWithPhoto() error = %v", err)
	}
	sum := sha256.Sum256(data)
	if detail.Photo == nil || detail.Photo.Reference != "inline" || detail.Photo.SizeBytes != len(data) ||
		detail.Photo.MIMEType != "image/png" || detail.Photo.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("photo metadata = %#v", detail.Photo)
	}
	if image == nil || image.MIMEType != "image/png" || len(image.Data) != len(data) {
		t.Fatalf("photo image = %#v", image)
	}
	if GetContact := detail.HasPhoto; !GetContact {
		t.Fatal("hasPhoto must be true for a stored photo")
	}
}

func TestPhotoWriteRefusals(t *testing.T) {
	validPNG := pngBytes(1024)
	tests := []struct {
		name  string
		input PhotoInput
		code  Code
	}{
		{
			name:  "oversize",
			input: PhotoInput{MIMEType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(pngBytes(MaxPhotoBytes + 1))},
			code:  CodePayloadTooLarge,
		},
		{name: "unsupported media type", input: PhotoInput{MIMEType: "image/gif", DataBase64: base64.StdEncoding.EncodeToString(validPNG)}, code: CodeValidation},
		{name: "signature mismatch", input: PhotoInput{MIMEType: "image/jpeg", DataBase64: base64.StdEncoding.EncodeToString(validPNG)}, code: CodeValidation},
		{name: "not base64", input: PhotoInput{MIMEType: "image/png", DataBase64: "not base64 at all"}, code: CodeValidation},
		{name: "empty", input: PhotoInput{MIMEType: "image/png", DataBase64: ""}, code: CodeValidation},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := &crudFixture{card: v3Card("photo-card", "Photo Card"), href: "/home/book/photo.vcf", etag: `"p1"`}
			client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
			book := discoveredBook(t, client)
			_, err := client.UpdateContact(context.Background(), &UpdateContactInput{
				AddressBook: book.Identifier, UID: "photo-card", Patch: ContactPatch{Photo: &test.input},
			})
			requireCode(t, err, test.code)
			if puts := fixture.recordsFor(http.MethodPut); len(puts) != 0 {
				t.Fatalf("refused photo still issued %d PUT requests", len(puts))
			}
		})
	}
}

func TestPhotoRemovalOnUpdate(t *testing.T) {
	card := v3Card("photo-card", "Photo Card",
		"PHOTO;ENCODING=b;TYPE=PNG:"+base64.StdEncoding.EncodeToString(pngBytes(64)),
		"X-UNKNOWN:keep me")
	fixture := &crudFixture{card: card, href: "/home/book/photo.vcf", etag: `"p1"`}
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	if _, err := client.UpdateContact(context.Background(), &UpdateContactInput{
		AddressBook: book.Identifier, UID: "photo-card", Patch: ContactPatch{RemovePhoto: true},
	}); err != nil {
		t.Fatalf("UpdateContact() error = %v", err)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	if strings.Contains(body, "PHOTO") {
		t.Fatalf("PHOTO property survived removal:\n%s", body)
	}
	if !strings.Contains(body, "X-UNKNOWN:keep me") {
		t.Fatalf("unknown property was not preserved:\n%s", body)
	}
}

func TestCreateWritesLabelledGroupsAndFullFields(t *testing.T) {
	fixture := &crudFixture{href: "/home/book/created.vcf", etag: `"c1"`}
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	photo := pngBytes(1024)
	input := &CreateContactInput{
		AddressBook:  book.Identifier,
		DisplayName:  "Full Card",
		Organization: "Synthetic Org",
		Department:   "Engineering",
		Title:        "Engineer",
		Nickname:     "nick",
		Birthday:     "1970-01-02",
		ShowAs:       "company",
		Notes:        "note",
		URLs: []TypedValue{
			{Label: "homePage", Value: "https://example.invalid/home"},
			{Label: "office", Value: "https://example.invalid/work"},
		},
		RelatedNames:   []RelatedName{{Label: "friend", Value: "Related Person"}},
		OtherDates:     []ContactDate{{Type: "anniversary", Label: "anniversary", Date: "2015-06-20"}},
		SocialProfiles: []SocialProfile{{Type: "twitter", Label: "twitter label", Value: "https://twitter.example/synthetic"}},
		IMPP:           []TypedValue{{Type: "work", Label: "im label", Value: "xmpp:synthetic@example.invalid"}},
		Photo:          &PhotoInput{MIMEType: "image/png", DataBase64: base64.StdEncoding.EncodeToString(photo)},
	}
	if _, err := client.CreateContact(context.Background(), input); err != nil {
		t.Fatalf("CreateContact() error = %v", err)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	// The writer folds long lines at 75 octets, so the assertions read the
	// unfolded text of the card.
	flat := strings.ReplaceAll(body, "\r\n ", "")
	for _, required := range []string{
		"ORG:Synthetic Org;Engineering",
		"X-ABSHOWAS:COMPANY",
		"item1.URL:https://example.invalid/home",
		"item1.X-ABLABEL:_$!<HomePage>!$_",
		"item2.URL:https://example.invalid/work",
		"item2.X-ABLABEL:office",
		".X-ABRELATEDNAMES:Related Person",
		"X-ABLABEL:_$!<Friend>!$_",
		".X-ABDATE;TYPE=anniversary:2015-06-20",
		"X-ABLABEL:_$!<Anniversary>!$_",
		".X-SOCIALPROFILE;TYPE=twitter:https://twitter.example/synthetic",
		"X-ABLABEL:twitter label",
		".IMPP;TYPE=work:xmpp:synthetic@example.invalid",
		"PHOTO;ENCODING=b;TYPE=PNG:" + base64.StdEncoding.EncodeToString(photo),
	} {
		if !strings.Contains(flat, required) {
			t.Fatalf("created card is missing %q:\n%s", required, body)
		}
	}
	// The written card must decode again with the same modelled labels.
	written, version, raw, err := decodeRawCard([]byte(body))
	if err != nil {
		t.Fatalf("created card does not decode: %v", err)
	}
	detail := cardDetail(newCardView(written, raw), version, book.Identifier, `"c1"`)
	if len(detail.URLs) != 2 || detail.URLs[0].Label != "homePage" || detail.URLs[1].Label != "office" {
		t.Fatalf("round-trip urls = %#v", detail.URLs)
	}
	if len(detail.RelatedNames) != 1 || detail.RelatedNames[0].Label != "friend" {
		t.Fatalf("round-trip relatedNames = %#v", detail.RelatedNames)
	}
	if len(detail.OtherDates) != 1 || detail.OtherDates[0].Date != "2015-06-20" {
		t.Fatalf("round-trip otherDates = %#v", detail.OtherDates)
	}
	if detail.Department != "Engineering" || detail.ShowAs != "company" {
		t.Fatalf("round-trip department/showAs = %q/%q", detail.Department, detail.ShowAs)
	}
	if detail.Photo == nil || detail.Photo.SizeBytes != len(photo) {
		t.Fatalf("round-trip photo = %#v", detail.Photo)
	}
}

func TestUpdateReplacesLabelledListAndKeepsUnknownProperty(t *testing.T) {
	card := "BEGIN:VCARD\r\nVERSION:3.0\r\nUID:labelled\r\nFN:Labelled\r\nN:Labelled;;;;\r\n" +
		"item1.URL:https://example.invalid/old\r\nitem1.X-ABLabel:_$!<HomePage>!$_\r\n" +
		"X-UNKNOWN:keep me\r\nEND:VCARD\r\n"
	fixture := &crudFixture{card: card, href: "/home/book/labelled.vcf", etag: `"l1"`}
	client := NewClient(fixture, "https://contacts.icloud.com/", allowContactsHost)
	book := discoveredBook(t, client)
	urls := []TypedValue{{Label: "office", Value: "https://example.invalid/new"}}
	if _, err := client.UpdateContact(context.Background(), &UpdateContactInput{
		AddressBook: book.Identifier, UID: "labelled", Patch: ContactPatch{URLs: &urls},
	}); err != nil {
		t.Fatalf("UpdateContact() error = %v", err)
	}
	body := fixture.recordsFor(http.MethodPut)[0].body
	if !strings.Contains(body, "URL:https://example.invalid/new") || !strings.Contains(body, "X-ABLABEL:office") {
		t.Fatalf("new labelled URL missing:\n%s", body)
	}
	if strings.Contains(body, "_$!<HomePage>!$_") {
		t.Fatalf("stale label survived the replacement:\n%s", body)
	}
	if !strings.Contains(body, "X-UNKNOWN:keep me") {
		t.Fatalf("unknown property was not preserved:\n%s", body)
	}
}

func TestLabelMappingUsesStableEnums(t *testing.T) {
	if got := decodeAppleLabel("_$!<Home>!$_"); got != "home" {
		t.Fatalf("standard home label = %q", got)
	}
	if got := decodeAppleLabel("Work label"); got != "Work label" {
		t.Fatalf("custom label = %q", got)
	}
	if got := decodeAppleLabel("_$!<Guest>!$_"); got != "Guest" {
		t.Fatalf("unknown standard label = %q, want its inner text", got)
	}
	if got := encodeAppleLabel("home"); got != "_$!<Home>!$_" {
		t.Fatalf("encoded home label = %q", got)
	}
	if got := encodeAppleLabel("custom note"); got != "custom note" {
		t.Fatalf("encoded custom label = %q", got)
	}
	if validAppleLabel(strings.Repeat("x", maxTypeBytes+1)) {
		t.Fatal("an oversize custom label was accepted")
	}
}

func TestFullFieldCountsAreBounded(t *testing.T) {
	var extras []string
	for index := 0; index <= maxRelatedNames; index++ {
		extras = append(extras,
			"RELATED"+string(rune('A'+index))+".X-ABRELATEDNAMES:Related "+string(rune('A'+index)))
	}
	card, version, raw, err := decodeRawCard([]byte(v3Card("bounded", "Bounded", extras...)))
	if err != nil {
		t.Fatal(err)
	}
	detail := cardDetail(newCardView(card, raw), version, "book", `"e"`)
	if len(detail.RelatedNames) != maxRelatedNames {
		t.Fatalf("relatedNames = %d, want %d", len(detail.RelatedNames), maxRelatedNames)
	}
	found := false
	for _, truncation := range detail.TruncatedFields {
		if truncation.Field == "relatedNames" && truncation.Omitted == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("truncatedFields = %#v, want one omitted related name", detail.TruncatedFields)
	}
}

func TestUnsupportedDateAndShowAsAreNamed(t *testing.T) {
	card := v3Card("odd", "Odd",
		"X-ABDATE:--06-20",
		"X-ABShowAs:IGNORE")
	decoded, version, raw, err := decodeRawCard([]byte(card))
	if err != nil {
		t.Fatal(err)
	}
	detail := cardDetail(newCardView(decoded, raw), version, "book", `"e"`)
	if len(detail.OtherDates) != 0 {
		t.Fatalf("otherDates = %#v, want none", detail.OtherDates)
	}
	joined := strings.Join(detail.UnsupportedFields, ",")
	if !strings.Contains(joined, "otherDates") || !strings.Contains(joined, "showAs") {
		t.Fatalf("unsupportedFields = %v", detail.UnsupportedFields)
	}
}
