package reminders

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Reminder list operations (#290). A list holds reminders, so its create,
// update, and delete are separate effects from the reminder writes.

// ListArgs are the create_reminder_list arguments.
type ListArgs struct {
	Title string  `json:"title"`
	Color *string `json:"color,omitempty"`
}

// ListUpdateArgs are the update_reminder_list arguments.
type ListUpdateArgs struct {
	ID    string
	Title Field[string]
	Color Field[string]
}

// HasChanges reports whether at least one field is set.
func (a ListUpdateArgs) HasChanges() bool { return a.Title.Set || a.Color.Set }

// MarshalJSON writes the set fields only. A cleared field is JSON null.
func (a ListUpdateArgs) MarshalJSON() ([]byte, error) {
	return encodeFields([]jsonEntry{
		{key: "id", set: true, value: a.ID},
		{key: "title", set: a.Title.Set, null: a.Title.Null, value: a.Title.Value},
		{key: "color", set: a.Color.Set, null: a.Color.Null, value: a.Color.Value},
	})
}

// DeleteListArgs are the delete_reminder_list arguments. ConfirmName must
// match the stored title.
type DeleteListArgs struct {
	ID              string `json:"id"`
	ConfirmName     string `json:"confirm_name"`
	DeleteReminders bool   `json:"delete_reminders"`
}

// ListMutationResult is the create and update list result. It carries the
// list as the store kept it.
type ListMutationResult struct {
	List         List `json:"list"`
	ColorApplied bool `json:"color_applied"`
}

// DeleteListResult is the delete list result.
type DeleteListResult struct {
	Deleted          bool   `json:"deleted"`
	ID               string `json:"id"`
	Title            string `json:"title"`
	DeletedReminders int    `json:"deleted_reminders"`
}

// Check verifies a list mutation result, so a helper bug cannot reach a
// caller.
func (r *ListMutationResult) Check() error {
	if r.List.ID == "" {
		return fmt.Errorf("list mutation result has no list")
	}
	return r.List.checkColor()
}

// Check verifies a delete list result.
func (r *DeleteListResult) Check() error {
	if !r.Deleted {
		return fmt.Errorf("list delete result is not a deletion")
	}
	return nil
}

// ParseListColor checks a caller color. An empty value means the store
// default. The value is #RRGGBB or #RRGGBBAA.
func ParseListColor(value string) error {
	if value == "" {
		return nil
	}
	if len(value) != 7 && len(value) != 9 {
		return fmt.Errorf("color must be #RRGGBB or #RRGGBBAA")
	}
	if value[0] != '#' {
		return fmt.Errorf("color must be #RRGGBB or #RRGGBBAA")
	}
	for index := 1; index < len(value); index++ {
		byteValue := value[index]
		digit := byteValue >= '0' && byteValue <= '9'
		upper := byteValue >= 'A' && byteValue <= 'F'
		lower := byteValue >= 'a' && byteValue <= 'f'
		if !digit && !upper && !lower {
			return fmt.Errorf("color must be #RRGGBB or #RRGGBBAA")
		}
	}
	return nil
}

// NormalizeListColor returns the upper case form of a color, so a caller can
// compare it with the stored value.
func NormalizeListColor(value string) string {
	upper := make([]byte, len(value))
	for index := 0; index < len(value); index++ {
		byteValue := value[index]
		if byteValue >= 'a' && byteValue <= 'f' {
			byteValue -= 'a' - 'A'
		}
		upper[index] = byteValue
	}
	return string(upper)
}

// ColorsMatch reports whether a stored color equals a requested one. An
// opaque #RRGGBB and its #RRGGBBFF form are the same color.
func ColorsMatch(stored, wanted string) bool {
	left := NormalizeListColor(stored)
	right := NormalizeListColor(wanted)
	if left == "" || right == "" {
		return false
	}
	if left == right {
		return true
	}
	if len(left) == 9 && len(right) == 7 && left[7:] == "FF" {
		return left[:7] == right
	}
	if len(left) == 7 && len(right) == 9 && right[7:] == "FF" {
		return right[:7] == left
	}
	return false
}

// ValidListTitle accepts 1 to 1,024 bytes of text that is not blank.
func ValidListTitle(value string) bool {
	if len(value) > MaxTitleBytes || strings.TrimSpace(value) == "" {
		return false
	}
	return cleanText(value, false)
}

// jsonEntry is one field of an encoded request.
type jsonEntry struct {
	key   string
	set   bool
	null  bool
	value any
}

// encodeFields writes a JSON object of the set fields in order.
func encodeFields(entries []jsonEntry) ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	first := true
	for _, entry := range entries {
		if !entry.set {
			continue
		}
		if !first {
			buffer.WriteByte(',')
		}
		first = false
		key, err := json.Marshal(entry.key)
		if err != nil {
			return nil, err
		}
		buffer.Write(key)
		buffer.WriteByte(':')
		value := entry.value
		if entry.null {
			value = nil
		}
		var inner bytes.Buffer
		encoder := json.NewEncoder(&inner)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(value); err != nil {
			return nil, err
		}
		buffer.Write(bytes.TrimRight(inner.Bytes(), "\n"))
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}
