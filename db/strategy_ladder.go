package db

import "encoding/json"

type StrategyLadder struct {
	NegativeStreak   int  `json:"negative_streak"`
	DepthPriorityCap int  `json:"depth_priority_cap,omitempty"`
	BreadthRequired  bool `json:"breadth_required"`
	BreadthActive    bool `json:"breadth_active"`
}

// StrategyLadder counts completed, evidenced negative intents. Interrupted work
// and missing evidence never become negative results. Three consecutive negative
// intents preserve depth work at low priority while requiring another axis.
func (s *ExplorationStore) StrategyLadder() (StrategyLadder, error) {
	out := StrategyLadder{}
	rows, err := s.db.Query(`SELECT i.state,EXISTS(SELECT 1 FROM exploration_edges e JOIN exploration_nodes f ON f.id=e.dst_id
 WHERE e.src_id=i.id AND e.rel='yields' AND f.kind='fact' AND f.payload->>'outcome'='negative'
 AND f.payload->>'confidence'='observed' AND f.payload->>'provenance' IN ('recorded_activity','operator_input')),
 EXISTS(SELECT 1 FROM exploration_edges e JOIN exploration_nodes f ON f.id=e.dst_id WHERE e.src_id=i.id AND e.rel='yields' AND
 (f.kind='finding' OR (f.kind='fact' AND f.payload->>'outcome'='positive')))
 FROM exploration_nodes i WHERE i.exploration_id=$1 AND i.kind='intent' AND i.state IN ('done','blocked','exhausted','stopped')
 ORDER BY i.completed_at DESC NULLS LAST,i.id DESC LIMIT 20`, s.expID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var state string
		var negative, positive bool
		if err := rows.Scan(&state, &negative, &positive); err != nil {
			rows.Close()
			return out, err
		}
		if state != "done" || !negative || positive {
			break
		}
		out.NegativeStreak++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if out.NegativeStreak >= 3 {
		out.BreadthRequired = true
		out.DepthPriorityCap = 2
	}
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM exploration_nodes WHERE exploration_id=$1 AND kind='intent' AND state IN ('open','running') AND payload->>'strategy_axis' IN ('breadth','change_axis'))`, s.expID).Scan(&out.BreadthActive); err != nil {
		return out, err
	}
	return out, nil
}

func (s *ExplorationStore) TaskTargetRiskContext() (json.RawMessage, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT jsonb_build_object('task_level',t.ext_noise_level,'profiles',COALESCE((SELECT jsonb_agg(jsonb_build_object('host',r.host,'response_level',r.response_level,'business_impact',r.business_impact,'discovery_risk',r.discovery_risk)) FROM target_risk r WHERE r.task_id=t.id),'[]'::jsonb)) FROM tasks t WHERE t.exploration_id=$1 AND t.deleted_at IS NULL`, s.expID).Scan(&raw)
	return raw, err
}
