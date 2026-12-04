package server

import (
	"encoding/json"
	"log"

	actool "github.com/Autumn-27/norma/tool"
)

// New adapters are opt-in on fresh databases. Existing bindings and switches
// survive, including catalog rows imported from builds with different inputs.
func (s *Server) seedExpertCapabilityTools() {
	tools := append(s.expertCredentialTools(), s.expertSessionTools()...)
	for _, tool := range tools {
		canonical, err := json.Marshal(tool.InputSchema())
		if err != nil {
			continue
		}
		if err := s.m.pg.SeedTool(tool.Name(), tool.Description(), canonical, json.RawMessage(`[]`)); err != nil {
			log.Printf("[experts] seed %s: %v", tool.Name(), err)
			continue
		}
		row, err := s.m.pg.GetTool(tool.Name())
		if err != nil || row == nil || !row.System || row.Kind != "builtin" {
			continue
		}
		var previous map[string]any
		if err := json.Unmarshal(row.Schema, &previous); err != nil {
			log.Printf("[experts] decode %s schema: %v", tool.Name(), err)
			continue
		}
		repaired, _ := json.Marshal(expertCapabilitySchema(tool, previous))
		// Only the code-owned input contract changes. Preserve operator prose,
		// enabled/deferred flags, execution configuration and per-role bindings.
		if _, err := s.m.pg.Exec(`UPDATE tools SET schema=$3::jsonb,updated_at=now()
 WHERE key=$1 AND system AND kind='builtin' AND schema=$2::jsonb
 AND schema IS DISTINCT FROM $3::jsonb`, tool.Name(), string(row.Schema), string(repaired)); err != nil {
			log.Printf("[experts] repair %s input contract: %v", tool.Name(), err)
		}
	}
}

func expertCapabilitySchema(tool actool.CoreTool, previous map[string]any) map[string]any {
	// Work on a copy: constructors can share schema maps across enumerations.
	raw, _ := json.Marshal(tool.InputSchema())
	var schema map[string]any
	_ = json.Unmarshal(raw, &schema)
	schema["additionalProperties"] = false
	oldProperties, _ := previous["properties"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	for key, value := range properties {
		property, _ := value.(map[string]any)
		old, _ := oldProperties[key].(map[string]any)
		if property == nil || old == nil || property["type"] != old["type"] {
			continue
		}
		if description, ok := old["description"].(string); ok {
			property["description"] = description
		}
		// Only bounded, compatible scalar defaults can be retained. Handler
		// validation still applies when a decorated tool injects a default.
		if value, ok := old["default"]; ok && compatibleExpertDefault(property, value) {
			property["default"] = value
		}
	}
	return schema
}

func compatibleExpertDefault(property map[string]any, value any) bool {
	switch property["type"] {
	case "string":
		text, ok := value.(string)
		if !ok || len(text) > 4096 {
			return false
		}
		if options, ok := property["enum"].([]any); ok {
			for _, option := range options {
				if option == text {
					return true
				}
			}
			return false
		}
		return true
	case "integer", "number":
		number, ok := value.(float64)
		if !ok {
			return false
		}
		if minimum, ok := property["minimum"].(float64); ok && number < minimum {
			return false
		}
		if maximum, ok := property["maximum"].(float64); ok && number > maximum {
			return false
		}
		return property["type"] != "integer" || number == float64(int64(number))
	case "boolean":
		_, ok := value.(bool)
		return ok
	}
	return false
}
