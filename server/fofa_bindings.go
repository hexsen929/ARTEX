package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ensureFOFABinding only fills an absent FOFA visibility relation. In particular,
// it must not replace a user's disabled row or widen an existing tool-level rule
// into server-wide access. This is separate from the ordinary visibility toggle,
// whose intended behavior is to change an existing enabled/disabled choice.
func (s *Server) ensureFOFABinding(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	pg := s.pg(w)
	if pg == nil {
		return
	}
	serverID, ok := fofaPositiveID(r.PathValue("id"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "positive MCP id required")
		return
	}
	var input struct {
		AgentID     *string `json:"agent_id"`
		MCPToolName *string `json:"mcp_tool_name"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.AgentID == nil || input.MCPToolName == nil || *input.MCPToolName != "" {
		writeErr(w, http.StatusBadRequest, "agent_id string and empty mcp_tool_name required")
		return
	}
	agentID, ok := fofaPositiveID(*input.AgentID)
	if !ok {
		writeErr(w, http.StatusBadRequest, "positive agent id required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	tx, err := pg.BeginTx(ctx, nil)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA binding transaction unavailable")
		return
	}
	defer tx.Rollback()
	// Serialize concurrent bootstrap attempts for this exact agent/MCP pair.
	// The subsequent predicate also respects every pre-existing scoped row.
	lockKey := "openai-fofa-binding:" + strconv.FormatInt(serverID, 10) + ":" + strconv.FormatInt(agentID, 10)
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, lockKey); err != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA binding transaction failed")
		return
	}
	var serverName string
	err = tx.QueryRowContext(ctx, `SELECT name FROM mcp_servers WHERE id=$1 FOR SHARE`, serverID).Scan(&serverName)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "MCP does not exist")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA MCP lookup failed")
		return
	}
	if !strings.EqualFold(serverName, "fofa") {
		writeErr(w, http.StatusBadRequest, "missing-only defaults are supported for FOFA only")
		return
	}
	var existingAgent int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM agents WHERE id=$1 FOR KEY SHARE`, agentID).Scan(&existingAgent)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "agent does not exist")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA agent lookup failed")
		return
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO agent_visibility(agent_id,resource_kind,resource_id,mcp_tool_name,enabled)
SELECT $1,'mcp',$2,'',true
WHERE NOT EXISTS(SELECT 1 FROM agent_visibility WHERE agent_id=$1 AND resource_kind='mcp' AND resource_id=$2)
ON CONFLICT(agent_id,resource_kind,resource_id,mcp_tool_name) DO NOTHING`, agentID, serverID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA binding insert failed")
		return
	}
	count, err := result.RowsAffected()
	if err != nil || tx.Commit() != nil {
		writeErr(w, http.StatusInternalServerError, "FOFA binding commit failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "inserted": count == 1})
}

func fofaPositiveID(raw string) (int64, bool) {
	value, err := strconv.ParseInt(raw, 10, 64)
	return value, err == nil && value > 0 && strconv.FormatInt(value, 10) == raw
}
