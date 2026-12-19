package webroutes

import (
	"encoding/json"
	"io"
	"net/http"
)

// Minimal Odoo JSON-RPC envelope helpers, shared by current and future
// (Phase 6 call_kw) endpoints. Error shape mirrors Odoo's:
// {"jsonrpc":"2.0","id":...,"error":{"code":0,"message":...,"data":{...}}}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	ID      json.RawMessage `json:"id"`
}

func writeRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, odooName, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(id),
		"error": map[string]any{
			"code":    0,
			"message": "Odoo Server Error",
			"data": map[string]any{
				"name":      odooName,
				"message":   message,
				"arguments": []any{message},
				"context":   map[string]any{},
			},
		},
	})
}

func unmarshalParams(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, v)
}

func parseRPC(r *http.Request) (rpcRequest, bool) {
	var req rpcRequest
	data, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		return req, false
	}
	if err := json.Unmarshal(data, &req); err != nil {
		return req, false
	}
	return req, true
}
