package kb

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// EntryPatch carries only explicit editorial changes. Counters, local identity,
// creation/attribution metadata and source-finding evidence links are immutable.
type EntryPatch map[string]json.RawMessage

func EditableFields() []string {
	return []string{"title", "kind", "category", "cve", "component", "versions", "severity", "language", "source", "source_url", "description", "usage", "content", "verified", "verified_note", "tags", "polarity"}
}

func ApplyPatch(e Entry, patch EntryPatch) (Entry, error) {
	if len(patch) == 0 {
		return e, fmt.Errorf("patch must contain at least one editorial field")
	}
	allowed := map[string]bool{}
	for _, key := range EditableFields() {
		allowed[key] = true
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return e, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		return e, err
	}
	for key, value := range patch {
		trimmed := bytes.TrimSpace(value)
		if !allowed[key] || len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			return e, fmt.Errorf("unsupported or null editorial field %q", key)
		}
		fields[key] = value
	}
	raw, err = json.Marshal(fields)
	if err != nil {
		return e, err
	}
	var updated Entry
	if err = json.Unmarshal(raw, &updated); err != nil {
		return e, fmt.Errorf("invalid editorial field type: %w", err)
	}
	if err = updated.Validate(); err != nil {
		return e, err
	}
	return updated, nil
}
