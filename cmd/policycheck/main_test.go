package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
)

func TestOfflineCheck(t *testing.T) {
	now := time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	if err := check("../../examples/policy.json", now, &out); err != nil || out.String() != "OK environment=test-only version=mock-0001 deployments=2\n" {
		t.Fatal("valid policy lint failed", err)
	}
	out.Reset()
	path := filepath.Join(t.TempDir(), "policy.json")
	for _, input := range []string{"", `{"untrusted_field":"untrusted_value"}`, strings.Repeat(" ", config.MaxBytes+1)} {
		if input != "" {
			if err := os.WriteFile(path, []byte(input), 0600); err != nil {
				t.Fatal(err)
			}
		}
		err := check(path, now, &out)
		if err == nil || strings.Contains(err.Error(), "untrusted") || out.Len() != 0 {
			t.Fatal("invalid input accepted or echoed")
		}
	}
}
