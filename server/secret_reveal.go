package server

import (
	"encoding/json"
	"net/http"
	"strconv"
)

type secretRevealRequest struct {
	Resource string `json:"resource"`
	ID       string `json:"id"`
	Field    string `json:"field"`
	Key      string `json:"key"`
	TaskID   string `json:"task_id"`
}

// Lists remain masked. Only an explicit, authenticated POST returns one value
// to the operator; none of these values are logged or put in a cacheable URL.
func (s *Server) revealStoredSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, private")
	w.Header().Set("Pragma", "no-cache")
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req secretRevealRequest
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, "invalid secret selection")
		return
	}
	value, found := "", false
	readField := func(raw json.RawMessage, key string) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) == nil {
			v, ok := fields[key]
			if ok && json.Unmarshal(v, &value) == nil {
				found = true
			}
		}
	}
	numericID, _ := strconv.ParseInt(req.ID, 10, 64)
	switch req.Resource {
	case "mcp":
		if req.Field != "env" || req.Key == "" || numericID <= 0 {
			break
		}
		rows, err := pg.ListMCP()
		if err != nil {
			writeErr(w, 500, "could not read stored configuration")
			return
		}
		for _, row := range rows {
			if row.ID == numericID {
				readField(row.Env, req.Key)
				break
			}
		}
	case "llm_profile":
		if numericID <= 0 {
			break
		}
		row, err := pg.ProfileByID(numericID)
		if err != nil {
			writeErr(w, 500, "could not read stored model configuration")
			return
		}
		if row == nil {
			break
		}
		switch req.Field {
		case "api_key":
			value, found = row.APIKey, true
		case "proxy":
			value, found = row.Proxy, true
		case "custom_headers":
			value, found = row.CustomHeaders, true
		}
	case "tool":
		row, err := pg.GetTool(req.ID)
		if err != nil {
			writeErr(w, 500, "could not read stored tool configuration")
			return
		}
		if row == nil || row.System {
			break
		}
		if req.Field == "body" || req.Field == "proxy" {
			readField(row.Exec, req.Field)
		} else if req.Field == "header" && req.Key != "" {
			var exec struct {
				Headers json.RawMessage `json:"headers"`
			}
			if json.Unmarshal(row.Exec, &exec) == nil {
				readField(exec.Headers, req.Key)
			}
		}
	case "setting":
		if req.Field != "value" {
			break
		}
		switch req.ID {
		case "web_search_proxy", "global_proxy", "brave_search_api_key", "tavily_search_api_key", "keenable_search_api_key":
			var err error
			value, found, err = pg.GetSetting(req.ID)
			if err != nil {
				writeErr(w, 500, "could not read stored setting")
				return
			}
		}
	case "task_credential":
		taskID, err := strconv.ParseInt(req.TaskID, 10, 64)
		if err != nil || taskID <= 0 || numericID <= 0 || req.Field != "password" {
			break
		}
		if _, ok := s.m.Task(req.TaskID); !ok {
			break
		}
		rows, err := pg.TaskCredentials(taskID)
		if err != nil {
			writeErr(w, 500, "could not read stored task credential")
			return
		}
		for _, row := range rows {
			if row.ID == numericID {
				value, found = row.Password, true
				break
			}
		}
	}
	if !found {
		writeErr(w, 404, "stored value not found")
		return
	}
	writeJSON(w, 200, map[string]string{"value": value})
}
