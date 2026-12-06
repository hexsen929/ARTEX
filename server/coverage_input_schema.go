package server

import (
	"encoding/json"
	"log"

	"github.com/hexsen929/openai/agent"
)

// Existing databases override code schemas. Fill the missing nested coverage
// contract without changing operator descriptions, bindings or enabled flags.
func (s *Server) seedCoverageInputSchema() {
	row, err := s.m.pg.GetTool("record_coverage")
	if err != nil {
		log.Printf("[coverage] read record_coverage schema: %v", err)
		return
	}
	if row == nil || !row.System || row.Kind != "builtin" {
		return
	}
	var schema map[string]any
	if err := json.Unmarshal(row.Schema, &schema); err != nil {
		log.Printf("[coverage] decode record_coverage schema: %v", err)
		return
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok {
		return
	}
	properties["discovery_artifact"] = agent.DiscoveryArtifactInputSchema()
	raw, err := json.Marshal(schema)
	if err != nil {
		return
	}
	if _, err := s.m.pg.Exec(`UPDATE tools SET schema=$2::jsonb, updated_at=now()
WHERE key='record_coverage' AND system AND kind='builtin'
 AND schema=$1::jsonb AND schema IS DISTINCT FROM $2::jsonb`, string(row.Schema), string(raw)); err != nil {
		log.Printf("[coverage] repair record_coverage schema: %v", err)
	}
}
