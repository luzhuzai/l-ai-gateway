package toolprotocol_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	tp "github.com/luzhuzai/l-ai-gateway/internal/toolprotocol"
)

// Keep the independent application declaration in sync with the closed
// grammar exercised by TestV55StrictArguments.
func TestDeclaration(t *testing.T) {
	b, err := os.ReadFile("../../contracts/next/set_ticket_priority.json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"name": tp.SetPriority,
		"parameters": map[string]any{
			"type": "object", "additionalProperties": false,
			"required": []any{"ticket", "priority"},
			"properties": map[string]any{
				"ticket":   map[string]any{"type": "string", "pattern": `^T-[1-9][0-9]{0,7}$`},
				"priority": map[string]any{"type": "string", "enum": []any{"normal", "high"}},
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("unexpected tools.next declaration")
	}
}
