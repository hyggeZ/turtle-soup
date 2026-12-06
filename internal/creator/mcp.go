package creator

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"time"

	"turtle-soup/internal/harness"
)

// ServeMCP exposes only the public catalog tool over the local stdio transport.
func ServeMCP(ctx context.Context, in io.Reader, out io.Writer, search Search) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 4096), 64<<10)
	encoder := json.NewEncoder(out)
	initialized := false
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			Method  string          `json:"method"`
			ID      json.RawMessage `json:"id"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			if err = encoder.Encode(rpcError(nil, -32700, "Parse error")); err != nil {
				return err
			}
			continue
		}
		if req.JSONRPC != "2.0" || req.Method == "" || !validRPCID(req.ID) {
			if err := encoder.Encode(rpcError(nil, -32600, "Invalid request")); err != nil {
				return err
			}
			continue
		}
		if len(req.ID) == 0 {
			continue
		}
		if !initialized && req.Method != "initialize" && req.Method != "ping" {
			if err := encoder.Encode(rpcError(req.ID, -32002, "Server not initialized")); err != nil {
				return err
			}
			continue
		}
		var result any
		switch req.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(req.Params, &params) != nil || params.ProtocolVersion == "" {
				if err := encoder.Encode(rpcError(req.ID, -32602, "Invalid initialization parameters")); err != nil {
					return err
				}
				continue
			}
			const supported = "2025-06-18"
			result = map[string]any{
				"protocolVersion": supported, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]string{"name": "turtle-soup-catalog", "version": "1.0.0"},
			}
			initialized = true
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": []map[string]any{{
				"name": "search_public", "description": "搜索公开海龟汤题面",
				"inputSchema": json.RawMessage(searchSchema), "annotations": map[string]bool{"readOnlyHint": true},
			}}}
		case "tools/call":
			var args struct {
				Name      string `json:"name"`
				Arguments struct {
					Query string `json:"query"`
				} `json:"arguments"`
				Meta json.RawMessage `json:"_meta"`
			}
			if harness.DecodeObject(req.Params, &args) != nil || args.Name != "search_public" || !boundedText(args.Arguments.Query, 1, 160) {
				if err := encoder.Encode(rpcError(req.ID, -32602, "Unknown tool or invalid arguments")); err != nil {
					return err
				}
				continue
			}
			callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			hits, err := search.Find(callCtx, args.Arguments.Query, false)
			cancel()
			if err != nil {
				result = mcpContent("暂时无法读取公开题库", true)
			} else {
				raw, _ := json.Marshal(hits)
				result = mcpContent(string(raw), false)
			}
		default:
			if err := encoder.Encode(rpcError(req.ID, -32601, "Method not found")); err != nil {
				return err
			}
			continue
		}
		if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func validRPCID(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch value.(type) {
	case float64, string:
		return true
	}
	return false
}

func rpcError(id json.RawMessage, code int, message string) any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}}
}

func mcpContent(value string, failed bool) any {
	return map[string]any{"isError": failed, "content": []map[string]string{{"type": "text", "text": value}}}
}
