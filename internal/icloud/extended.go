package icloud

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/emersion/go-ical"
)

// The live probe wrote these properties through CalDAV and read them back
// unchanged, so they are part of the writable event surface.
const (
	propStructuredLocation = "X-APPLE-STRUCTURED-LOCATION"
	propTravelDuration     = "X-APPLE-TRAVEL-DURATION"
	propTravelAdvisory     = "X-APPLE-TRAVEL-ADVISORY-BEHAVIOR"

	paramStructuredTitle   = "X-TITLE"
	paramStructuredAddress = "X-ADDRESS"
	paramStructuredRadius  = "X-APPLE-RADIUS"

	// geoValuePrefix starts an X-APPLE-STRUCTURED-LOCATION URI value.
	geoValuePrefix = "geo:"

	// maxLocationRadius bounds X-APPLE-RADIUS in metres.
	maxLocationRadius = 100000

	// maxTravelDuration bounds X-APPLE-TRAVEL-DURATION.
	maxTravelDuration = 24 * time.Hour

	// maxAlarmDescriptionBytes bounds the VALARM DISPLAY text.
	maxAlarmDescriptionBytes = 512

	// travelAdvisoryAutomatic is the advisory behaviour Apple clients store
	// next to a travel duration.
	travelAdvisoryAutomatic = "AUTOMATIC"
)

// StructuredLocation is the X-APPLE-STRUCTURED-LOCATION map pin of an event.
type StructuredLocation struct {
	// Title is X-TITLE.
	Title string `json:"title,omitempty"`
	// Address is X-ADDRESS.
	Address string `json:"address,omitempty"`
	// Latitude and Longitude are decimal degrees.
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	// Radius is X-APPLE-RADIUS in metres. Zero means the server omitted it.
	Radius float64 `json:"radius,omitempty"`
}

// ValidateStructuredLocation bounds a map pin before any network access.
func ValidateStructuredLocation(spec *StructuredLocation) error {
	if spec == nil {
		return NewValidationError("structured_location cannot be nil")
	}
	if err := validateStructuredLocationGeometry(spec); err != nil {
		return err
	}
	if err := ValidateWriteTextField("structured_location.title", spec.Title, MaxLocationLen); err != nil {
		return err
	}
	if err := ValidateWriteTextField("structured_location.address", spec.Address, MaxLocationLen); err != nil {
		return err
	}
	// X-TITLE and X-ADDRESS are parameter values, not TEXT values: a
	// quoted-string cannot carry a double quote or a control character. A
	// newline stays allowed because RFC 6868 encodes it as ^n.
	if err := validateStructuredParamText("structured_location.title", spec.Title); err != nil {
		return err
	}
	return validateStructuredParamText("structured_location.address", spec.Address)
}

// validateStructuredLocationGeometry bounds the coordinates and the radius.
// The text fields have their own rules for a write and for a read.
func validateStructuredLocationGeometry(spec *StructuredLocation) error {
	if math.IsNaN(spec.Latitude) || math.IsInf(spec.Latitude, 0) || spec.Latitude < -90 || spec.Latitude > 90 {
		return NewValidationError("structured_location.latitude must be between -90 and 90")
	}
	if math.IsNaN(spec.Longitude) || math.IsInf(spec.Longitude, 0) || spec.Longitude < -180 || spec.Longitude > 180 {
		return NewValidationError("structured_location.longitude must be between -180 and 180")
	}
	if math.IsNaN(spec.Radius) || math.IsInf(spec.Radius, 0) || spec.Radius < 0 || spec.Radius > maxLocationRadius {
		return NewValidationError(fmt.Sprintf("structured_location.radius must be between 0 and %d metres", maxLocationRadius))
	}
	return nil
}

// validateStructuredParamText rejects a value a parameter quoted-string cannot
// carry. A double quote has no escape in this server's writer, so the caller is
// asked to change the value instead of receiving a mangled pin.
func validateStructuredParamText(name, value string) error {
	for _, r := range value {
		switch {
		case r == '"':
			return NewValidationError(name + " must not contain a double quote")
		case r == '\n':
			continue
		case r < 0x20 || r == 0x7f:
			return NewValidationError(name + " contains a forbidden control character")
		}
	}
	return nil
}

// buildStructuredLocationProp builds the property in the recorded shape:
// VALUE=URI with X-TITLE, X-ADDRESS, and X-APPLE-RADIUS parameters and a
// geo: latitude,longitude value.
func buildStructuredLocationProp(spec *StructuredLocation) (*ical.Prop, error) {
	if err := ValidateStructuredLocation(spec); err != nil {
		return nil, err
	}
	prop := ical.NewProp(propStructuredLocation)
	prop.Params.Set(ical.ParamValue, "URI")
	if spec.Title != "" {
		prop.Params.Set(paramStructuredTitle, escapeParamText(spec.Title))
	}
	if spec.Address != "" {
		prop.Params.Set(paramStructuredAddress, escapeParamText(spec.Address))
	}
	if spec.Radius > 0 {
		prop.Params.Set(paramStructuredRadius, formatRadius(spec.Radius))
	}
	prop.Value = geoValuePrefix + formatCoordinate(spec.Latitude) + "," + formatCoordinate(spec.Longitude)
	return prop, nil
}

// parseStructuredLocationProp reads the property. A malformed value is an
// error: the caller keeps the property untouched on write and reports no pin.
func parseStructuredLocationProp(prop *ical.Prop) (*StructuredLocation, error) {
	if prop == nil {
		return nil, fmt.Errorf("structured location is missing")
	}
	value := strings.TrimSpace(prop.Value)
	if !strings.HasPrefix(strings.ToLower(value), geoValuePrefix) {
		return nil, fmt.Errorf("structured location is not a geo URI")
	}
	coordinates := value[len(geoValuePrefix):]
	latitudeText, longitudeText, ok := strings.Cut(coordinates, ",")
	if !ok {
		return nil, fmt.Errorf("structured location has no longitude")
	}
	latitude, err := strconv.ParseFloat(strings.TrimSpace(latitudeText), 64)
	if err != nil {
		return nil, fmt.Errorf("structured location latitude is invalid")
	}
	longitude, err := strconv.ParseFloat(strings.TrimSpace(longitudeText), 64)
	if err != nil {
		return nil, fmt.Errorf("structured location longitude is invalid")
	}
	spec := &StructuredLocation{
		Title:     unescapeParamText(prop.Params.Get(paramStructuredTitle)),
		Address:   unescapeParamText(prop.Params.Get(paramStructuredAddress)),
		Latitude:  latitude,
		Longitude: longitude,
	}
	if raw := strings.TrimSpace(prop.Params.Get(paramStructuredRadius)); raw != "" {
		if radius, rerr := strconv.ParseFloat(raw, 64); rerr == nil && radius >= 0 && radius <= maxLocationRadius {
			spec.Radius = radius
		}
	}
	// A read applies the geometry and length rules only: another client may
	// have written a double quote in X-TITLE, and the pin still has to be
	// reportable. The write validation is stricter.
	if err := validateStructuredLocationGeometry(spec); err != nil {
		return nil, fmt.Errorf("structured location is out of range")
	}
	if err := ValidateTextField("structured_location.title", spec.Title, MaxLocationLen); err != nil {
		return nil, fmt.Errorf("structured location title is out of range")
	}
	if err := ValidateTextField("structured_location.address", spec.Address, MaxLocationLen); err != nil {
		return nil, fmt.Errorf("structured location address is out of range")
	}
	return spec, nil
}

// formatCoordinate writes six decimal places, the precision the recorded value
// used.
func formatCoordinate(value float64) string {
	return strconv.FormatFloat(value, 'f', 6, 64)
}

// formatRadius writes at most one decimal place.
func formatRadius(value float64) string {
	return strconv.FormatFloat(math.Round(value*10)/10, 'f', -1, 64)
}

// escapeParamText applies RFC 6868 to a parameter value this server writes: a
// caret becomes ^^ and a newline becomes ^n. Nothing else is escaped here.
//
// The separators ; : , are legal inside a quoted-string, and go-ical writes a
// quoted-string as soon as a value contains one of them. A double quote and a
// control character never reach this function, because the validator refuses
// them first. No live probe has recorded how Calendar.app writes a separator in
// X-TITLE or X-ADDRESS, so docs/caldav-compatibility.md states that the quoted
// form is not live verified.
func escapeParamText(value string) string {
	replacer := strings.NewReplacer("^", "^^", "\n", "^n")
	return replacer.Replace(value)
}

// unescapeParamText decodes RFC 6868 for a value another client wrote. A caret
// followed by an undefined character stays as written.
func unescapeParamText(value string) string {
	if !strings.Contains(value, "^") {
		return value
	}
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '^' || i+1 >= len(value) {
			out.WriteByte(value[i])
			continue
		}
		switch value[i+1] {
		case '^':
			out.WriteByte('^')
			i++
		case 'n', 'N':
			out.WriteByte('\n')
			i++
		case '\'':
			out.WriteByte('"')
			i++
		default:
			out.WriteByte(value[i])
		}
	}
	return out.String()
}

// ValidateAlarmSpecs bounds the alarm list on create and update.
func ValidateAlarmSpecs(specs []AlarmSpec) error {
	if len(specs) > MaxAlarms {
		return NewValidationError(fmt.Sprintf("at most %d alarms allowed", MaxAlarms))
	}
	for _, spec := range specs {
		if spec.Disable {
			continue
		}
		if _, _, err := parseTriggerSpec(spec.Trigger); err != nil {
			return err
		}
		switch strings.ToUpper(strings.TrimSpace(spec.RelatedTo)) {
		case "", "START", "END":
		default:
			return NewValidationError("alarm related_to must be START or END")
		}
		if len(spec.Description) > maxAlarmDescriptionBytes {
			return NewValidationError(fmt.Sprintf("alarm description is too long (max %d UTF-8 bytes)", maxAlarmDescriptionBytes))
		}
		if strings.ContainsAny(spec.Description, "\x00\r\n") {
			return NewValidationError("alarm description must not contain NUL, CR, or LF")
		}
	}
	return nil
}

// triggerForm classifies a TRIGGER value.
type triggerForm int

const (
	triggerRelative triggerForm = iota
	triggerAbsolute
)

// parseTriggerSpec classifies one TRIGGER value. A duration must be a whole
// number of minutes within the alarm window; a DATE-TIME must be UTC.
func parseTriggerSpec(raw string) (triggerForm, string, error) {
	// Reject control characters on the raw value: the trim below would hide a
	// trailing line break.
	if strings.ContainsAny(raw, "\x00\r\n") {
		return triggerRelative, "", NewValidationError("alarm trigger must not contain NUL, CR, or LF")
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return triggerRelative, "", NewValidationError("each alarm needs a trigger, for example -PT15M, PT30M, or 20270310T070000Z")
	}
	if strings.HasPrefix(strings.ToUpper(value), "P") || strings.HasPrefix(strings.ToUpper(value), "-P") || strings.HasPrefix(strings.ToUpper(value), "+P") {
		normalized := strings.TrimPrefix(strings.ToUpper(value), "+")
		duration, err := parseICalDuration(normalized)
		if err != nil || duration == 0 || duration%time.Minute != 0 {
			return triggerRelative, "", NewValidationError("alarm trigger duration must be a whole number of minutes, for example -PT15M")
		}
		if duration > time.Duration(maxAlarmMinutes)*time.Minute || duration < -time.Duration(maxAlarmMinutes)*time.Minute {
			return triggerRelative, "", NewValidationError(fmt.Sprintf("alarm trigger must be within %d minutes", maxAlarmMinutes))
		}
		return triggerRelative, normalized, nil
	}
	instant, err := time.Parse("20060102T150405Z", strings.ToUpper(value))
	if err != nil {
		return triggerAbsolute, "", NewValidationError("alarm trigger must be a duration such as -PT15M or a UTC value such as 20270310T070000Z")
	}
	if instant.Year() < 1970 || instant.Year() > 2200 {
		return triggerAbsolute, "", NewValidationError("alarm trigger instant is out of the accepted range")
	}
	return triggerAbsolute, instant.UTC().Format("20060102T150405Z"), nil
}

// buildAlarmComponents turns alarm specs into VALARM components. Only
// ACTION:DISPLAY is written: an EMAIL or AUDIO alarm can reach a remote
// resource, which this server never creates.
func buildAlarmComponents(specs []AlarmSpec) ([]*ical.Component, error) {
	if err := ValidateAlarmSpecs(specs); err != nil {
		return nil, err
	}
	var out []*ical.Component
	for _, spec := range specs {
		if spec.Disable {
			continue
		}
		form, value, err := parseTriggerSpec(spec.Trigger)
		if err != nil {
			return nil, err
		}
		alarm := ical.NewComponent(ical.CompAlarm)
		alarm.Props.SetText(ical.PropAction, "DISPLAY")
		description := spec.Description
		if description == "" {
			description = "Reminder"
		}
		alarm.Props.SetText(ical.PropDescription, description)
		trigger := ical.NewProp(ical.PropTrigger)
		trigger.Value = value
		if form == triggerAbsolute {
			trigger.Params.Set(ical.ParamValue, "DATE-TIME")
		} else if strings.EqualFold(strings.TrimSpace(spec.RelatedTo), "END") {
			trigger.Params.Set("RELATED", "END")
		}
		alarm.Props.Set(trigger)
		out = append(out, alarm)
		if len(out) >= MaxAlarms {
			break
		}
	}
	return out, nil
}

// normalizeTravelDuration validates X-APPLE-TRAVEL-DURATION and returns a
// canonical upper-case value. Zero and negative durations are refused, and so
// is anything longer than one day.
func normalizeTravelDuration(raw string) (string, error) {
	value := strings.ToUpper(strings.TrimSpace(raw))
	if value == "" {
		return "", NewValidationError("travel_duration cannot be empty")
	}
	duration, err := parseICalDuration(value)
	if err != nil || duration <= 0 {
		return "", NewValidationError("travel_duration must be an iCalendar duration such as PT30M or PT1H30M")
	}
	if duration > maxTravelDuration {
		return "", NewValidationError("travel_duration must not exceed 24 hours")
	}
	if duration%time.Minute != 0 {
		return "", NewValidationError("travel_duration must be a whole number of minutes")
	}
	return formatTravelDuration(duration), nil
}

func formatTravelDuration(duration time.Duration) string {
	hours := int(duration / time.Hour)
	minutes := int(duration%time.Hour) / int(time.Minute)
	switch {
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("PT%dH%dM", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("PT%dH", hours)
	default:
		return fmt.Sprintf("PT%dM", minutes)
	}
}

// travelDurationProps builds X-APPLE-TRAVEL-DURATION and its advisory
// behaviour, which Apple clients read together.
func travelDurationProps(value string) ([]*ical.Prop, error) {
	normalized, err := normalizeTravelDuration(value)
	if err != nil {
		return nil, err
	}
	proposal := ical.NewProp(propTravelDuration)
	proposal.Params.Set(ical.ParamValue, "DURATION")
	proposal.Value = normalized
	advisory := ical.NewProp(propTravelAdvisory)
	advisory.Value = travelAdvisoryAutomatic
	return []*ical.Prop{proposal, advisory}, nil
}

// applyStructuredLocation writes or clears the map pin on a VEVENT. It also
// keeps the plain LOCATION in sync with the pin title, as Apple clients do,
// unless the caller supplied a location of its own.
func applyStructuredLocation(vevent *ical.Event, spec *StructuredLocation, keepLocation bool) error {
	if spec == nil {
		vevent.Props.Del(propStructuredLocation)
		return nil
	}
	prop, err := buildStructuredLocationProp(spec)
	if err != nil {
		return err
	}
	vevent.Props.Set(prop)
	if keepLocation {
		return nil
	}
	if spec.Title != "" {
		vevent.Props.SetText(ical.PropLocation, spec.Title)
	}
	return nil
}

// applyTravelDuration writes or clears the travel properties. A refused value
// leaves the existing properties in place: the build runs before any removal.
func applyTravelDuration(vevent *ical.Event, value string) error {
	if strings.TrimSpace(value) == "" {
		vevent.Props.Del(propTravelDuration)
		vevent.Props.Del(propTravelAdvisory)
		return nil
	}
	props, err := travelDurationProps(value)
	if err != nil {
		return err
	}
	vevent.Props.Del(propTravelDuration)
	vevent.Props.Del(propTravelAdvisory)
	for _, prop := range props {
		vevent.Props.Set(prop)
	}
	return nil
}
