package recovery

import (
	"errors"
	"strings"
	"testing"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

func TestDurableConsumer(t *testing.T) {
	dir := Directory(t.TempDir())
	e := Event{ID: "00000000-0000-4000-8000-000000000001", Kind: "HELD"}
	if err := dir.Publish(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	if err := Directory(string(dir)).Publish(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	e.Kind = "PENDING"
	if !errors.Is(dir.Publish(t.Context(), e), domain.ErrInvalidEvidence) {
		t.Fatal("replaced a delivered event")
	}
}

func TestBillDecoder(t *testing.T) {
	base := `{"kind":"line","provider_ref":"p","provider_request_id":"q","line":"l","revision":0`
	for _, tail := range []string{`}`, `,"amount_nanos":null}`, `,"amount_nanos":-1}`, `,"amount_nanos":1.2}`,
		`,"amount_nanos":0,"amount_nanos":1}`, `,"amount_nanos":0,"extra":1}`, `,"amount_nanos":0}{}`} {
		if _, err := DecodeBill(strings.NewReader(base + tail)); err == nil {
			t.Fatal("invalid bill accepted")
		}
	}
	if _, err := DecodeBill(strings.NewReader(base + `,"amount_nanos":0}`)); err != nil {
		t.Fatal(err)
	}
}
