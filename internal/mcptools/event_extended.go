package mcptools

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// The extended event fields (#292) are written with the shapes the live probe
// recorded as preserved: VALARM DISPLAY triggers, X-APPLE-STRUCTURED-LOCATION
// next to LOCATION, and X-APPLE-TRAVEL-DURATION. TRANSP is the existing
// transparency parameter: OPAQUE is busy and TRANSPARENT is free.

const (
	// maxAlarmDescription is the DISPLAY text bound, mirrored by the schema.
	maxAlarmDescription = 512
	// maxLocationRadius bounds structured_location.radius in metres.
	maxLocationRadius = 100000
)

// alarmItemsSchema is the item schema of the alarms array. The trigger is one
// RFC 5545 value per entry: a signed duration (-PT15M before, PT30M after) or
// an absolute UTC DATE-TIME.
func alarmItemsSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"trigger":     map[string]any{"type": "string", "maxLength": maxAlarmTrigger},
			"related_to":  map[string]any{"type": "string", "enum": []string{"START", "END"}},
			"description": map[string]any{"type": "string", "maxLength": maxAlarmDescription},
		},
		"required": []string{"trigger"},
	}
}

// structuredLocationSchema is the complete object schema of
// structured_location. A pin without a coordinate is meaningless, so both are
// required inside the object.
func structuredLocationSchema(description string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"description":          description,
		"required":             []string{"latitude", "longitude"},
		"properties": map[string]any{
			"title":     map[string]any{"type": "string", "maxLength": icloud.MaxLocationLen},
			"address":   map[string]any{"type": "string", "maxLength": icloud.MaxLocationLen},
			"latitude":  map[string]any{"type": "number", "minimum": -90, "maximum": 90},
			"longitude": map[string]any{"type": "number", "minimum": -180, "maximum": 180},
			"radius":    map[string]any{"type": "number", "minimum": 0, "maximum": maxLocationRadius},
		},
	}
}

// withStructuredLocation publishes the structured_location parameter. The
// object needs its own required list and description, which mcp.WithObject
// cannot express for a nested object.
func withStructuredLocation(description string) mcp.ToolOption {
	return func(tool *mcp.Tool) {
		tool.InputSchema.Properties["structured_location"] = structuredLocationSchema(description)
	}
}

const (
	// maxAlarmTrigger bounds the trigger value, mirrored by the schema.
	maxAlarmTrigger = 64

	alarmsParamDescription = "Up to 5 DISPLAY alarms. One TRIGGER per entry: -PT15M before, PT30M after, or an absolute UTC value. Replaces every alarm."
)

// parseAlarmsArg reads the alarms array. A missing key returns nil, false. An
// empty array returns an empty, non-nil slice, which clears every alarm.
func parseAlarmsArg(req mcp.CallToolRequest) ([]icloud.AlarmSpec, bool, error) {
	raw, present := req.GetArguments()["alarms"]
	if !present {
		return nil, false, nil
	}
	if raw == nil {
		return []icloud.AlarmSpec{}, true, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, true, fmt.Errorf("alarms must be an array of objects")
	}
	if len(items) > icloud.MaxAlarms {
		return nil, true, fmt.Errorf("at most %d alarms allowed", icloud.MaxAlarms)
	}
	specs := make([]icloud.AlarmSpec, 0, len(items))
	for index, item := range items {
		fields, ok := item.(map[string]any)
		if !ok {
			return nil, true, fmt.Errorf("alarms[%d] must be an object", index)
		}
		spec, err := parseAlarmItem(fields, index)
		if err != nil {
			return nil, true, err
		}
		specs = append(specs, spec)
	}
	if err := icloud.ValidateAlarmSpecs(specs); err != nil {
		return nil, true, err
	}
	return specs, true, nil
}

func parseAlarmItem(fields map[string]any, index int) (icloud.AlarmSpec, error) {
	spec := icloud.AlarmSpec{}
	for key, value := range fields {
		switch key {
		case "trigger":
			text, ok := value.(string)
			if !ok {
				return spec, fmt.Errorf("alarms[%d].trigger must be a string", index)
			}
			spec.Trigger = text
		case "related_to":
			text, ok := value.(string)
			if !ok {
				return spec, fmt.Errorf("alarms[%d].related_to must be a string", index)
			}
			spec.RelatedTo = strings.ToUpper(strings.TrimSpace(text))
		case "description":
			text, ok := value.(string)
			if !ok {
				return spec, fmt.Errorf("alarms[%d].description must be a string", index)
			}
			spec.Description = text
		default:
			return spec, fmt.Errorf("alarms[%d] contains an unknown field", index)
		}
	}
	if strings.TrimSpace(spec.Trigger) == "" {
		return spec, fmt.Errorf("alarms[%d].trigger cannot be empty", index)
	}
	return spec, nil
}

// parseStructuredLocationArg reads the structured_location object. It requires
// both coordinates and refuses an unknown field.
func parseStructuredLocationArg(req mcp.CallToolRequest) (*icloud.StructuredLocation, error) {
	raw, present := req.GetArguments()["structured_location"]
	if !present {
		return nil, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("structured_location must be an object")
	}
	spec := &icloud.StructuredLocation{}
	hasLatitude := false
	hasLongitude := false
	for key, value := range fields {
		switch key {
		case "title":
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("structured_location.title must be a string")
			}
			spec.Title = text
		case "address":
			text, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("structured_location.address must be a string")
			}
			spec.Address = text
		case "latitude", "longitude", "radius":
			number, err := alarmFloat(value)
			if err != nil {
				return nil, fmt.Errorf("structured_location.%s must be a number", key)
			}
			switch key {
			case "latitude":
				spec.Latitude, hasLatitude = number, true
			case "longitude":
				spec.Longitude, hasLongitude = number, true
			default:
				spec.Radius = number
			}
		default:
			return nil, fmt.Errorf("structured_location contains an unknown field")
		}
	}
	if !hasLatitude || !hasLongitude {
		return nil, fmt.Errorf("structured_location needs latitude and longitude")
	}
	if err := icloud.ValidateStructuredLocation(spec); err != nil {
		return nil, err
	}
	return spec, nil
}

func alarmFloat(value any) (float64, error) {
	switch typed := value.(type) {
	case float64:
		return typed, nil
	case int:
		return float64(typed), nil
	case int64:
		return float64(typed), nil
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, fmt.Errorf("not a number")
		}
		return parsed, nil
	default:
		return 0, fmt.Errorf("not a number")
	}
}
