package contacts

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/emersion/go-vcard"
)

// Apple vCard extension properties modeled by this package.
const (
	appleRelatedNamesField  = "X-ABRELATEDNAMES"
	appleDateField          = "X-ABDATE"
	appleSocialProfileField = "X-SOCIALPROFILE"
	appleLabelField         = "X-ABLABEL"
	appleShowAsField        = "X-ABSHOWAS"
	imppField               = "IMPP"
)

// maxPhotoReadBytes bounds the inline photo this package decodes for metadata.
// It is larger than MaxPhotoBytes so a card written by another client still
// reports its size and digest.
const maxPhotoReadBytes = 512 << 10

// appleStandardLabelWire maps a stable label enum to the Apple standard label
// wire form. A caller writes the enum, never the wire form.
var appleStandardLabelWire = map[string]string{
	"home":        "_$!<Home>!$_",
	"work":        "_$!<Work>!$_",
	"other":       "_$!<Other>!$_",
	"mobile":      "_$!<Mobile>!$_",
	"iphone":      "_$!<iPhone>!$_",
	"ipad":        "_$!<iPad>!$_",
	"ipod":        "_$!<iPod>!$_",
	"main":        "_$!<Main>!$_",
	"homePage":    "_$!<HomePage>!$_",
	"school":      "_$!<School>!$_",
	"anniversary": "_$!<Anniversary>!$_",
	"mother":      "_$!<Mother>!$_",
	"father":      "_$!<Father>!$_",
	"parent":      "_$!<Parent>!$_",
	"sister":      "_$!<Sister>!$_",
	"brother":     "_$!<Brother>!$_",
	"child":       "_$!<Child>!$_",
	"friend":      "_$!<Friend>!$_",
	"spouse":      "_$!<Spouse>!$_",
	"partner":     "_$!<Partner>!$_",
	"assistant":   "_$!<Assistant>!$_",
	"manager":     "_$!<Manager>!$_",
	"custom":      "_$!<Custom>!$_",
}

// appleStandardLabelEnums is the reverse lookup, keyed by the lowercased wire
// form so a differently cased server value still maps to its enum.
var appleStandardLabelEnums = func() map[string]string {
	enums := make(map[string]string, len(appleStandardLabelWire))
	for enum, wire := range appleStandardLabelWire {
		enums[strings.ToLower(wire)] = enum
	}
	return enums
}()

// validAppleLabel reports whether a caller label is a standard enum or custom
// text that fits the label budget.
func validAppleLabel(label string) bool {
	if label == "" {
		return true
	}
	if _, ok := appleStandardLabelWire[label]; ok {
		return true
	}
	return len(label) <= maxTypeBytes && !strings.ContainsAny(label, "\r\n")
}

// decodeAppleLabel maps a stored label value to a stable enum value, or to the
// custom label text. An unknown standard form keeps its decoded inner text.
func decodeAppleLabel(value string) string {
	trimmed := strings.TrimSpace(value)
	const prefix, suffix = "_$!<", ">!$_"
	if strings.HasPrefix(trimmed, prefix) && strings.HasSuffix(trimmed, suffix) && len(trimmed) > len(prefix)+len(suffix) {
		inner := trimmed[len(prefix) : len(trimmed)-len(suffix)]
		if enum, ok := appleStandardLabelEnums[strings.ToLower(prefix+inner+suffix)]; ok {
			return enum
		}
		return truncateUTF8(decodeTextValue(inner), maxTypeBytes)
	}
	return truncateUTF8(decodeTextValue(trimmed), maxTypeBytes)
}

// appleLabelValue returns the label value for the go-vcard encoder, which
// escapes text values itself.
func appleLabelValue(label string) string {
	if wire, ok := appleStandardLabelWire[label]; ok {
		return wire
	}
	return label
}

// encodeAppleLabel maps a caller label to its escaped stored text form.
func encodeAppleLabel(label string) string {
	if wire, ok := appleStandardLabelWire[label]; ok {
		return wire
	}
	return escapeTextValue(label)
}

// groupKey normalizes an Apple item group name for case-insensitive lookup.
func groupKey(group string) string {
	return strings.ToUpper(strings.TrimSpace(group))
}

// groupLabels maps each Apple item group to its decoded label.
func (v cardView) groupLabels() map[string]string {
	var labels map[string]string
	record := func(fields []*vcard.Field) {
		for _, field := range fields {
			if field == nil || field.Group == "" {
				continue
			}
			if labels == nil {
				labels = make(map[string]string)
			}
			labels[groupKey(field.Group)] = decodeAppleLabel(field.Value)
		}
	}
	record(v.card[appleLabelField])
	if v.raw != nil && labels == nil {
		// A decoder that dropped the companion still left the raw property.
		for _, property := range v.raw.properties {
			if property.name == appleLabelField && property.group != "" {
				if labels == nil {
					labels = make(map[string]string)
				}
				labels[groupKey(property.group)] = decodeAppleLabel(property.value)
			}
		}
	}
	return labels
}

func fieldLabel(labels map[string]string, group string) string {
	if labels == nil || group == "" {
		return ""
	}
	return labels[groupKey(group)]
}

// decodeInlinePhoto returns photo metadata and, when the card carries the
// image within the read bound, its bytes. iCloud stores a written photo as a
// remote URI reference, so most real cards report reference "remote".
func decodeInlinePhoto(field *vcard.Field) (*PhotoInfo, []byte) {
	if field == nil {
		return nil, nil
	}
	mimeType := photoMIMEType(field)
	value := strings.TrimSpace(field.Value)
	if value == "" {
		return &PhotoInfo{Reference: "inline", MIMEType: mimeType}, nil
	}
	if strings.EqualFold(field.Params.Get("VALUE"), "uri") || strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://") {
		return &PhotoInfo{Reference: "remote", MIMEType: mimeType}, nil
	}
	if mimeType == "" {
		mimeType = photoMIMETypeFromValue(value)
	}
	// A stored photo is base64 text. Whitespace is tolerated because a client
	// can fold the long line.
	compact := strings.NewReplacer(" ", "", "\t", "", "\r", "", "\n", "").Replace(value)
	if len(compact) > base64.StdEncoding.EncodedLen(maxPhotoReadBytes) {
		return &PhotoInfo{Reference: "inline", MIMEType: mimeType}, nil
	}
	data, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		// A client can store the value without padding.
		data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(compact, "="))
	}
	if err != nil || len(data) == 0 || len(data) > maxPhotoReadBytes {
		return &PhotoInfo{Reference: "inline", MIMEType: mimeType}, nil
	}
	if mimeType == "" {
		mimeType = sniffImageMIMEType(data)
	}
	sum := sha256.Sum256(data)
	return &PhotoInfo{
		Reference: "inline",
		MIMEType:  mimeType,
		SizeBytes: len(data),
		SHA256:    hex.EncodeToString(sum[:]),
	}, data
}

// photoMIMEType maps an Apple TYPE parameter to a media type.
func photoMIMEType(field *vcard.Field) string {
	for _, value := range field.Params.Types() {
		switch strings.ToLower(value) {
		case "png":
			return "image/png"
		case "jpeg", "jpg":
			return "image/jpeg"
		}
	}
	return ""
}

// photoMIMETypeFromValue reads the media type from a declared one, because a
// stored card can name only the base64 encoding.
func photoMIMETypeFromValue(value string) string {
	compact := strings.TrimSpace(value)
	decoded, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		return ""
	}
	return sniffImageMIMEType(decoded)
}

// sniffImageMIMEType recognizes the two photo formats iCloud accepts.
func sniffImageMIMEType(data []byte) string {
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return "image/jpeg"
	}
	return ""
}

// decodePhotoInput validates one caller photo and returns its bytes and media
// type. It refuses a size above MaxPhotoBytes and a type or signature that is
// not PNG or JPEG.
func decodePhotoInput(input *PhotoInput) ([]byte, string, error) {
	if input == nil {
		return nil, "", validationError("photo cannot be nil")
	}
	mimeType := strings.ToLower(strings.TrimSpace(input.MIMEType))
	if mimeType != "image/png" && mimeType != "image/jpeg" {
		return nil, "", validationError("photo.mime_type must be image/png or image/jpeg")
	}
	encoded := strings.TrimSpace(input.DataBase64)
	if encoded == "" {
		return nil, "", validationError("photo.data_base64 cannot be empty")
	}
	if len(encoded) > base64.StdEncoding.EncodedLen(MaxPhotoBytes) {
		return nil, "", newError(CodePayloadTooLarge, 0, "the photo exceeds its 200 KiB decoded limit")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, "", validationError("photo.data_base64 must be standard base64")
	}
	if len(data) == 0 {
		return nil, "", validationError("photo.data_base64 cannot be empty")
	}
	if len(data) > MaxPhotoBytes {
		return nil, "", newError(CodePayloadTooLarge, 0, "the photo exceeds its 200 KiB decoded limit")
	}
	if sniffImageMIMEType(data) != mimeType {
		return nil, "", validationError("photo.data_base64 does not hold a " + mimeType + " image")
	}
	return data, mimeType, nil
}

// photoTypeLabel returns the Apple TYPE parameter of a supported photo.
func photoTypeLabel(mimeType string) string {
	if mimeType == "image/png" {
		return "PNG"
	}
	return "JPEG"
}

// photoRawProperty renders the PHOTO property of a written card.
func photoRawProperty(data []byte, mimeType string) rawProperty {
	label := photoTypeLabel(mimeType)
	value := base64.StdEncoding.EncodeToString(data)
	return rawProperty{
		name:  vcard.FieldPhoto,
		value: value,
		raw:   []byte("PHOTO;ENCODING=b;TYPE=" + label + ":" + value + "\r\n"),
	}
}

// modeledRelatedNames decodes labeled X-ABRELATEDNAMES values.
func modeledRelatedNames(fields []*vcard.Field, labels map[string]string) ([]RelatedName, FieldTruncation) {
	truncation := FieldTruncation{Field: "relatedNames"}
	if len(fields) > maxRelatedNames {
		truncation.Omitted = len(fields) - maxRelatedNames
		fields = fields[:maxRelatedNames]
	}
	names := make([]RelatedName, 0, len(fields))
	for _, field := range fields {
		if field == nil {
			continue
		}
		if len(field.Value) > maxTextBytes {
			truncation.ValueTruncated = true
		}
		names = append(names, RelatedName{
			Label: fieldLabel(labels, field.Group),
			Value: truncateUTF8(field.Value, maxTextBytes),
		})
	}
	return names, truncation
}

// modeledOtherDates decodes labeled X-ABDATE values. A value that is not a
// valid YYYY-MM-DD date is reported as unsupported, never as raw text.
func modeledOtherDates(fields []*vcard.Field, labels map[string]string) ([]ContactDate, FieldTruncation, bool) {
	truncation := FieldTruncation{Field: "otherDates"}
	unsupported := false
	if len(fields) > maxOtherDates {
		truncation.Omitted = len(fields) - maxOtherDates
		fields = fields[:maxOtherDates]
	}
	dates := make([]ContactDate, 0, len(fields))
	for _, field := range fields {
		if field == nil {
			continue
		}
		if validateDate(field.Value) != nil {
			unsupported = true
			continue
		}
		dateType := ""
		if types := field.Params.Types(); len(types) > 0 {
			dateType = truncateUTF8(types[0], maxTypeBytes)
		}
		dates = append(dates, ContactDate{
			Type:  dateType,
			Label: fieldLabel(labels, field.Group),
			Date:  field.Value,
		})
	}
	return dates, truncation, unsupported
}

// modeledSocialProfiles decodes labeled X-SOCIALPROFILE values.
func modeledSocialProfiles(fields []*vcard.Field, labels map[string]string) ([]SocialProfile, FieldTruncation) {
	truncation := FieldTruncation{Field: "socialProfiles"}
	if len(fields) > maxSocialProfiles {
		truncation.Omitted = len(fields) - maxSocialProfiles
		fields = fields[:maxSocialProfiles]
	}
	profiles := make([]SocialProfile, 0, len(fields))
	for _, field := range fields {
		if field == nil {
			continue
		}
		if len(field.Value) > maxURLBytes {
			truncation.ValueTruncated = true
		}
		profileType := ""
		if types := field.Params.Types(); len(types) > 0 {
			profileType = truncateUTF8(types[0], maxTypeBytes)
		}
		profiles = append(profiles, SocialProfile{
			Type:  profileType,
			Label: fieldLabel(labels, field.Group),
			Value: truncateUTF8(field.Value, maxURLBytes),
		})
	}
	return profiles, truncation
}

// modeledShowAs decodes the Apple company card flag.
func modeledShowAs(field *vcard.Field) (string, bool) {
	if field == nil || strings.TrimSpace(field.Value) == "" {
		return "", false
	}
	if strings.EqualFold(strings.TrimSpace(field.Value), "COMPANY") {
		return "company", true
	}
	return "", true
}

// labelledValue is one written property together with its caller label.
type labelledValue struct {
	property rawProperty
	label    string
}

// groupAllocator assigns sequential Apple item groups. One allocator serves a
// whole card, because itemN groups share one namespace.
type groupAllocator struct{ next int }

func newGroupAllocator(raw *rawCard) *groupAllocator {
	highest := 0
	if raw != nil {
		for _, property := range raw.properties {
			if !strings.HasPrefix(strings.ToLower(property.group), "item") {
				continue
			}
			if index, err := strconv.Atoi(property.group[4:]); err == nil && index > highest {
				highest = index
			}
		}
	}
	return &groupAllocator{next: highest + 1}
}

// take returns the next unused group name.
func (a *groupAllocator) take() string {
	group := "item" + strconv.Itoa(a.next)
	a.next++
	return group
}

// typedHeader renders the property header of a typed value.
func typedHeader(name, valueType string) string {
	if valueType == "" {
		return name + ":"
	}
	return name + ";TYPE=" + valueType + ":"
}

// labelledPatchProperties builds the raw replacements of every labeled
// repeated property a patch replaces. Values keep the patch order.
func labelledPatchProperties(patch ContactPatch) map[string][]labelledValue {
	properties := make(map[string][]labelledValue)
	addTyped := func(fields []TypedValue, name string, escape func(string) string) {
		var values []labelledValue
		for _, field := range fields {
			value := escape(field.Value)
			values = append(values, labelledValue{
				property: rawProperty{name: name, value: value, raw: []byte(typedHeader(name, field.Type) + value + "\r\n")},
				label:    field.Label,
			})
		}
		properties[name] = values
	}
	if patch.Emails != nil {
		addTyped(*patch.Emails, vcard.FieldEmail, escapeTextValue)
	}
	if patch.Phones != nil {
		addTyped(*patch.Phones, vcard.FieldTelephone, escapeTextValue)
	}
	if patch.URLs != nil {
		addTyped(*patch.URLs, vcard.FieldURL, escapeTextValue)
	}
	if patch.IMPP != nil {
		addTyped(*patch.IMPP, imppField, escapeTextValue)
	}
	if patch.Addresses != nil {
		var values []labelledValue
		for _, address := range *patch.Addresses {
			value := escapeStructuredComponents([]string{
				address.PostOfficeBox, address.ExtendedAddress, address.StreetAddress,
				address.Locality, address.Region, address.PostalCode, address.Country,
			})
			values = append(values, labelledValue{
				property: rawProperty{name: vcard.FieldAddress, value: value, raw: []byte(typedHeader("ADR", address.Type) + value + "\r\n")},
				label:    address.Label,
			})
		}
		properties[vcard.FieldAddress] = values
	}
	if patch.RelatedNames != nil {
		var values []labelledValue
		for _, related := range *patch.RelatedNames {
			value := escapeTextValue(related.Value)
			values = append(values, labelledValue{
				property: rawProperty{name: appleRelatedNamesField, value: value, raw: []byte(appleRelatedNamesField + ":" + value + "\r\n")},
				label:    related.Label,
			})
		}
		properties[appleRelatedNamesField] = values
	}
	if patch.OtherDates != nil {
		var values []labelledValue
		for _, date := range *patch.OtherDates {
			value := escapeTextValue(date.Date)
			values = append(values, labelledValue{
				property: rawProperty{name: appleDateField, value: value, raw: []byte(typedHeader(appleDateField, date.Type) + value + "\r\n")},
				label:    date.Label,
			})
		}
		properties[appleDateField] = values
	}
	if patch.SocialProfiles != nil {
		var values []labelledValue
		for _, profile := range *patch.SocialProfiles {
			value := escapeTextValue(profile.Value)
			values = append(values, labelledValue{
				property: rawProperty{name: appleSocialProfileField, value: value, raw: []byte(typedHeader(appleSocialProfileField, profile.Type) + value + "\r\n")},
				label:    profile.Label,
			})
		}
		properties[appleSocialProfileField] = values
	}
	if patch.Photo != nil {
		if data, mimeType, err := decodePhotoInput(patch.Photo); err == nil {
			properties[vcard.FieldPhoto] = []labelledValue{{property: photoRawProperty(data, mimeType)}}
		}
	}
	return properties
}

// replacedLabelGroups returns the item groups whose label companion belongs to
// a replaced property and must not survive. A group in keptLabels keeps both
// its value identity and its stored label.
func replacedLabelGroups(raw *rawCard, names, keptLabels map[string]bool) map[string]bool {
	if raw == nil {
		return nil
	}
	replaced := make(map[string]bool)
	for _, property := range raw.properties {
		if property.group != "" && names[property.name] {
			replaced[property.group] = true
		}
	}
	drop := make(map[string]bool)
	for _, property := range raw.properties {
		if property.name == appleLabelField && property.group != "" && replaced[property.group] && !keptLabels[property.group] {
			drop[property.group] = true
		}
	}
	return drop
}

// selectedNames converts a property-name list to a set.
func selectedNames(names []string) map[string]bool {
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	return selected
}
