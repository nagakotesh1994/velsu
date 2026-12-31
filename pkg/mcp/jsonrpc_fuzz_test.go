package mcp

import (
	"encoding/json"
	"testing"
)

func FuzzValidateRPCID(f *testing.F) {
	for _, seed := range []string{
		``, `null`, `1`, `9007199254740993`, `-42`, `"req-1"`, `"a\"b"`,
		`true`, `false`, `[]`, `{}`, `{"x":1}`, `1e5`, `01`, `  "ok"  `,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		rawID, isNotif, ok := validateRPCID(json.RawMessage(data))
		if ok && !isNotif && len(rawID) == 0 {
			t.Fatalf("valid non-notification ID returned empty rawID for input %q", data)
		}
	})
}

func FuzzDecodeSingleJSON(f *testing.F) {
	for _, seed := range []string{
		`{}`, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, `{}{}`, `[]`, `null`, `""`, `{bad`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var dst rpcRequest
		_ = decodeSingleJSON(data, &dst)
	})
}
