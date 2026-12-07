package mcptools

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/ThomasCrouzet/icloud-mcp/internal/icloud"
)

// The create_event argument names that the published schema no longer lists.
// The tool accepts them until the next minor release, so a caller that still
// sends one does not break, and the handler sees the published form only.
const (
	legacyAlarmMinutesKey = "alarm_minutes_before"
	legacyAlarmsListKey   = "alarms_minutes"
	legacyClientUIDKey    = "client_uid"
)

// configureLegacyEventArguments installs the one-release bridge for the
// create_event argument names that left the published schema. Hooks run before
// the SDK input schema validation, so a rewritten request passes validation and
// reaches the handler.
//
// A legacy name is rewritten only when it can carry the published meaning:
//
//   - client_uid becomes idempotency_key, or drops when both names carry the
//     same value.
//   - alarm_minutes_before and alarms_minutes become entries of the alarms
//     array, with the whole-minute bounds that the handler used to enforce.
//   - beside the alarms array, alarm_minutes_before and alarms_minutes drop
//     when they ask for no alarm, because the previous release read such a
//     value as absent.
//
// A request that cannot be rewritten keeps the old name, and the input schema
// then refuses it as an unknown argument, as for any other unpublished name.
func configureLegacyEventArguments(s *server.MCPServer) {
	if s == nil {
		return
	}
	hooks := s.GetHooks()
	if hooks == nil {
		hooks = &server.Hooks{}
		server.WithHooks(hooks)(s)
	}
	hooks.AddBeforeCallTool(bridgeLegacyEventArguments)
}

func bridgeLegacyEventArguments(_ context.Context, _ any, request *mcp.CallToolRequest) {
	if request == nil || request.Params.Name != "create_event" {
		return
	}
	arguments, ok := request.Params.Arguments.(map[string]any)
	if !ok || arguments == nil {
		return
	}
	if !rewriteLegacyEventArguments(arguments) {
		return
	}
	// The validator reads the raw bytes of a request that came from the wire.
	// Keep them equal to the map that the handler reads.
	if len(request.Params.RawArguments) > 0 {
		encoded, err := json.Marshal(arguments)
		if err != nil {
			return
		}
		request.Params.RawArguments = encoded
	}
}

// rewriteLegacyEventArguments applies every rewrite that the request allows and
// reports whether the request changed.
func rewriteLegacyEventArguments(arguments map[string]any) bool {
	drops := make([]string, 0, 3)
	sets := make(map[string]any, 1)

	if value, present := arguments[legacyClientUIDKey]; present {
		if published, taken := arguments["idempotency_key"]; !taken {
			sets["idempotency_key"] = value
			drops = append(drops, legacyClientUIDKey)
		} else if sameArgumentValue(value, published) {
			drops = append(drops, legacyClientUIDKey)
		}
		// Two different values stay in place: the pair was a refusal before,
		// and the schema now refuses the old name.
	}

	if _, taken := arguments["alarms"]; !taken {
		if items, ok := legacyAlarmItems(arguments); ok {
			sets["alarms"] = items
			for _, key := range []string{legacyAlarmMinutesKey, legacyAlarmsListKey} {
				if _, present := arguments[key]; present {
					drops = append(drops, key)
				}
			}
		}
	} else {
		// Beside the array, a legacy alarm name that asks for no alarm adds
		// nothing to the request. The previous release read such a value as
		// absent, so the pair stays accepted. A legacy name that asks for an
		// alarm stays in place: two alarm forms at once were a refusal before,
		// and the schema now refuses the old name.
		for _, key := range []string{legacyAlarmMinutesKey, legacyAlarmsListKey} {
			if value, present := arguments[key]; present && legacyAlarmAsksForNoAlarm(key, value) {
				drops = append(drops, key)
			}
		}
	}

	if len(drops) == 0 && len(sets) == 0 {
		return false
	}
	for _, key := range drops {
		delete(arguments, key)
	}
	for key, value := range sets {
		arguments[key] = value
	}
	return true
}

// legacyAlarmItems converts the two minute-offset names into alarms entries.
// ok is false when a value does not name whole minutes in the accepted window,
// or when the entries would exceed the alarm limit, so the caller can keep the
// old name and get the schema refusal.
func legacyAlarmItems(arguments map[string]any) ([]any, bool) {
	_, single := arguments[legacyAlarmMinutesKey]
	_, list := arguments[legacyAlarmsListKey]
	if !single && !list {
		return nil, false
	}
	items := make([]any, 0, icloud.MaxAlarms)
	offset := func(minutes int) {
		if minutes > 0 {
			items = append(items, map[string]any{"trigger": "-PT" + strconv.Itoa(minutes) + "M"})
		}
	}
	if single {
		minutes, err := optionalIntArg(mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: arguments}}, legacyAlarmMinutesKey, 0)
		if err != nil || minutes < 0 || minutes > maxAlarmMinutesBefore {
			return nil, false
		}
		offset(minutes)
	}
	if list {
		text, ok := arguments[legacyAlarmsListKey].(string)
		if !ok {
			return nil, false
		}
		specs, err := parseAlarmsMinutesList(text)
		if err != nil {
			return nil, false
		}
		for _, spec := range specs {
			items = append(items, map[string]any{"trigger": spec.Trigger})
		}
	}
	if len(items) > icloud.MaxAlarms {
		return nil, false
	}
	return items, true
}

// legacyAlarmAsksForNoAlarm reports whether a legacy alarm name carries the
// value that asks for no alarm: a zero single offset, or an empty list.
func legacyAlarmAsksForNoAlarm(key string, value any) bool {
	switch key {
	case legacyAlarmMinutesKey:
		minutes, err := optionalIntArg(mcp.CallToolRequest{Params: mcp.CallToolParams{
			Arguments: map[string]any{key: value},
		}}, key, 0)
		return err == nil && minutes == 0
	case legacyAlarmsListKey:
		text, ok := value.(string)
		return ok && text == ""
	}
	return false
}

// sameArgumentValue compares two decoded argument values. Only strings take
// part, so a hostile object cannot panic the comparison.
func sameArgumentValue(left, right any) bool {
	leftText, leftOK := left.(string)
	rightText, rightOK := right.(string)
	return leftOK && rightOK && leftText == rightText
}
