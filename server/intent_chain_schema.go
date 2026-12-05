package server

import (
	"encoding/json"
	"log"

	"github.com/hexsen929/openai/agent"
)

// Optional schema extension for old catalogs. Existing properties, prompt text,
// tool enablement and operator bindings remain authoritative.
func (s *Server) seedIntentChainSchema() {
	for _, seed := range agent.BuiltinToolSeeds() {
		if seed.Key != "add_intent" {
			continue
		}
		properties, _ := seed.Schema["properties"].(map[string]any)
		value, err := json.Marshal(properties["chain_tags"])
		if err != nil {
			return
		}
		_, err = s.m.pg.Exec(`UPDATE tools SET schema=jsonb_set(schema,'{properties,chain_tags}',$1::jsonb,true),updated_at=now()
 WHERE key='add_intent' AND system AND NOT(COALESCE(schema->'properties','{}'::jsonb) ? 'chain_tags')`, string(value))
		if err != nil {
			log.Printf("[chains] extend add_intent schema: %v", err)
			return
		}
		// A stored catalog overrides the runtime schema for both accepted input
		// shapes. Adding the single-item property alone leaves batch intents
		// without an advertised chain selection on an upgraded installation.
		_, err = s.m.pg.Exec(`UPDATE tools SET schema=jsonb_set(schema,'{properties,intents,items,properties,chain_tags}',$1::jsonb,true),updated_at=now()
 WHERE key='add_intent' AND system
 AND jsonb_typeof(schema#>'{properties,intents,items,properties}')='object'
 AND NOT((schema#>'{properties,intents,items,properties}') ? 'chain_tags')`, string(value))
		if err != nil {
			log.Printf("[chains] extend add_intent batch schema: %v", err)
		}
		return
	}
}
