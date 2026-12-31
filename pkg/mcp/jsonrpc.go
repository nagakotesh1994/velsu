package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// JSON-RPC 2.0 standard error codes.
const (
	errCodeParseError     = -32700
	errCodeInvalidRequest = -32600
	errCodeMethodNotFound = -32601
	errCodeInvalidParams  = -32602
)

var (
	errBodyTooLarge = errors.New("mcp: request body exceeds maximum allowed size")
	nullID          = json.RawMessage("null")
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func readBoundedBody(body io.ReadCloser, maxBytes int64) ([]byte, error) {
	if body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errBodyTooLarge
	}
	return data, nil
}

func isBatchPayload(trimmed []byte) bool {
	return len(trimmed) > 0 && trimmed[0] == '['
}

// decodeSingleJSON strictly decodes exactly one JSON value from data and rejects
// any trailing data or second JSON value.
func decodeSingleJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing json.RawMessage
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after JSON value")
	}
	return nil
}

// parseBatchItems splits a JSON array payload into raw per-item messages while
// verifying there is no trailing data after the closing bracket.
func parseBatchItems(data []byte) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if err := decodeSingleJSON(data, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// validateRPCID enforces JSON-RPC 2.0 ID rules while preserving exact raw JSON
// representation so large integers (e.g. 9007199254740993) never lose precision
// through float64.
//
// Returns:
//   - isNotification=true when id is absent/omitted
//   - ok=false when id is an invalid JSON-RPC type (object, array, boolean, malformed)
//   - rawID containing the exact trimmed JSON bytes for string, number, or null
func validateRPCID(raw json.RawMessage) (rawID json.RawMessage, isNotification, ok bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, true, true
	}

	switch trimmed[0] {
	case 'n':
		if bytes.Equal(trimmed, nullID) {
			return nullID, false, true
		}
		return nil, false, false
	case '"':
		// Validate string JSON syntax without altering escape sequences or value.
		var s string
		if err := decodeSingleJSON(trimmed, &s); err != nil {
			return nil, false, false
		}
		cp := make(json.RawMessage, len(trimmed))
		copy(cp, trimmed)
		return cp, false, true
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		// Validate number syntax strictly while keeping exact raw bytes (no float64 rounding).
		var num json.Number
		if err := decodeSingleJSON(trimmed, &num); err != nil {
			return nil, false, false
		}
		cp := make(json.RawMessage, len(trimmed))
		copy(cp, trimmed)
		return cp, false, true
	default:
		// Reject objects ({...}), arrays ([...]), booleans (true/false), and anything else.
		return nil, false, false
	}
}

func makeRPCResult(id json.RawMessage, result any) rpcResponse {
	if len(id) == 0 {
		id = nullID
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result:  result,
	}
}

func makeRPCError(id json.RawMessage, code int, msg string) rpcResponse {
	if len(id) == 0 {
		id = nullID
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &rpcError{
			Code:    code,
			Message: msg,
		},
	}
}
