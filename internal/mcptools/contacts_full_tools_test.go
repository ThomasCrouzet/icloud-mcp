package mcptools

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/contacts"
)

func photoPNGBase64(size int) string {
	data := make([]byte, size)
	copy(data, "\x89PNG\r\n\x1a\n")
	return base64.StdEncoding.EncodeToString(data)
}

func TestGetContactIncludePhotoAddsImageContent(t *testing.T) {
	fake := &fakeContactsService{contact: &contacts.Contact{}}
	deps := contactsTestDeps(fake, nil)

	result, err := getContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook, "uid": "contact",
	}))
	if err != nil || result.IsError {
		t.Fatalf("get without photo returned err=%v result=%s", err, resultText(t, result))
	}
	if len(result.Content) != 1 {
		t.Fatalf("plain get contact count = %d, want 1", len(result.Content))
	}

	data := make([]byte, 32)
	copy(data, "\x89PNG\r\n\x1a\n")
	fake.photo = &contacts.PhotoImage{MIMEType: "image/png", Data: data}
	result, err = getContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook, "uid": "contact", "include_photo": true,
	}))
	if err != nil || result.IsError {
		t.Fatalf("get with photo returned err=%v result=%s", err, resultText(t, result))
	}
	if len(result.Content) != 2 {
		t.Fatalf("photo content count = %d, want text and image", len(result.Content))
	}
	image, ok := result.Content[1].(mcp.ImageContent)
	if !ok || image.MIMEType != "image/png" || image.Data == "" {
		t.Fatalf("second content item = %#v, want PNG image content", result.Content[1])
	}
}

func TestCreateContactParsesLabelledFieldsAndPhoto(t *testing.T) {
	fake := &fakeContactsService{createResult: contacts.CreateResult{AddressBook: contactsTestBook, UID: "uid-created"}}
	deps := contactsTestDeps(fake, nil)
	encoded := photoPNGBase64(64)
	result, err := createContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook,
		"name":         map[string]any{"givenName": "Ada"},
		"department":   "Engineering",
		"show_as":      "company",
		"emails":       []any{map[string]any{"type": "work", "label": "home", "value": "ada@example.test"}},
		"related_names": []any{
			map[string]any{"label": "friend", "value": "Related Person"},
		},
		"other_dates": []any{
			map[string]any{"type": "anniversary", "label": "anniversary", "date": "2015-06-20"},
		},
		"social_profiles": []any{
			map[string]any{"type": "twitter", "label": "twitter", "value": "https://twitter.example/ada"},
		},
		"impp":  []any{map[string]any{"type": "work", "label": "im", "value": "xmpp:ada@example.test"}},
		"photo": map[string]any{"mime_type": "image/png", "data_base64": encoded},
	}))
	if err != nil || result.IsError {
		t.Fatalf("create returned err=%v result=%s", err, resultText(t, result))
	}
	input := fake.snapshot().lastCreate
	if input == nil {
		t.Fatal("service did not receive create")
	}
	if input.Department != "Engineering" || input.ShowAs != "company" {
		t.Fatalf("department/showAs = %q/%q", input.Department, input.ShowAs)
	}
	if len(input.Emails) != 1 || input.Emails[0].Label != "home" {
		t.Fatalf("emails = %#v", input.Emails)
	}
	if len(input.RelatedNames) != 1 || input.RelatedNames[0].Label != "friend" {
		t.Fatalf("relatedNames = %#v", input.RelatedNames)
	}
	if len(input.OtherDates) != 1 || input.OtherDates[0].Date != "2015-06-20" {
		t.Fatalf("otherDates = %#v", input.OtherDates)
	}
	if len(input.SocialProfiles) != 1 || input.SocialProfiles[0].Type != "twitter" {
		t.Fatalf("socialProfiles = %#v", input.SocialProfiles)
	}
	if len(input.IMPP) != 1 || input.IMPP[0].Value != "xmpp:ada@example.test" {
		t.Fatalf("impp = %#v", input.IMPP)
	}
	if input.Photo == nil || input.Photo.MIMEType != "image/png" || input.Photo.DataBase64 != encoded {
		t.Fatalf("photo = %#v", input.Photo)
	}
}

func TestUpdateContactPhotoArgumentsAreStrict(t *testing.T) {
	fake := &fakeContactsService{updateResult: contacts.UpdateResult{AddressBook: contactsTestBook, UID: "uid-1"}}
	deps := contactsTestDeps(fake, nil)
	result, err := updateContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook, "uid": "uid-1", "remove_photo": true,
	}))
	if err != nil || result.IsError {
		t.Fatalf("remove_photo update returned err=%v result=%s", err, resultText(t, result))
	}
	if patch := fake.snapshot().lastUpdate.Patch; !patch.RemovePhoto || patch.Photo != nil {
		t.Fatalf("remove_photo patch = %#v", patch)
	}

	conflict, err := updateContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook, "uid": "uid-1", "remove_photo": true,
		"photo": map[string]any{"mime_type": "image/png", "data_base64": photoPNGBase64(32)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	payload := contactsErrorPayloadFromResult(t, conflict)
	if payload.Code != string(contacts.CodeValidation) {
		t.Fatalf("conflicting photo arguments code = %q", payload.Code)
	}

	bad, err := updateContactHandler(deps)(context.Background(), contactsRequest(map[string]any{
		"address_book": contactsTestBook, "uid": "uid-1",
		"photo": map[string]any{"mime_type": "image/gif", "data_base64": photoPNGBase64(32)},
	}))
	if err != nil {
		t.Fatal(err)
	}
	payload = contactsErrorPayloadFromResult(t, bad)
	if payload.Code != string(contacts.CodeValidation) || !strings.Contains(strings.ToLower(payload.Message), "mime_type") {
		t.Fatalf("bad photo media type payload = %#v", payload)
	}
	if calls := fake.snapshot().updateCalls; calls != 1 {
		t.Fatalf("refused updates reached the service, calls = %d", calls)
	}
}
