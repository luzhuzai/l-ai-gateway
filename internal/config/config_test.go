package config_test

import (
	"bytes"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/config"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/pricing"
	"github.com/luzhuzai/l-ai-gateway/internal/testclock"
)

var now = time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC)

func example(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("../../examples/policy.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestV32MissingPriceKeepsPinnedAndNewRequests(t *testing.T) {
	store, err := config.NewStore("test-only", testclock.New(now))
	if err != nil {
		t.Fatal(err)
	}
	data := example(t)
	if err := store.Publish(data); err != nil {
		t.Fatal(err)
	}
	pinned := store.Current()
	next := bytes.ReplaceAll(data, []byte("mock-0001"), []byte("mock-0002"))
	missing := bytes.Replace(next, []byte(`"price_version":"lab-1"`), []byte(`"price_version":"missing"`), 1)
	if err := store.Publish(missing); err == nil {
		t.Fatal("accepted deployment with no price")
	}
	if store.Current() != pinned || pinned.Domain().Policy().Version != "mock-0001" ||
		pinned.Domain().Candidates()[0].Price.Version != "lab-1" {
		t.Fatal("failed publish changed a live snapshot")
	}
	if err := store.Publish(next); err != nil {
		t.Fatal(err)
	}
	if store.Current().Domain().Policy().Version != "mock-0002" || store.Previous() != pinned ||
		pinned.Domain().Policy().Version != "mock-0001" {
		t.Fatal("successful publish did not preserve the pinned version")
	}
}

func replace(t *testing.T, b []byte, old, next string) []byte {
	t.Helper()
	if !bytes.Contains(b, []byte(old)) {
		t.Fatal("fixture mismatch")
	}
	return bytes.Replace(b, []byte(old), []byte(next), 1)
}

func TestStrictOfflineLint(t *testing.T) {
	b := example(t)
	for name, tc := range map[string][2]string{
		"duplicate":                {`"alias":`, `"alias":"second","alias":`},
		"nested escaped duplicate": {`"price":`, `"pr\u0069ce":0,"price":`},
		"case collision":           {`"enabled":true`, `"ENABLED":false,"enabled":true`},
		"unknown":                  {`"features":`, `"unknown":true,"features":`},
		"null":                     {`"enabled":true`, `"enabled":null`},
		"missing weight":           {`"risk": 0.2, "load": 0.1`, `"risk": 0.3`},
		"invalid breaker":          {`"score":`, `"breaker":{"min_samples":0},"score":`},
		"invalid slots":            {`"ref":"lab-a"`, `"ref":"lab-a","max_concurrent":0`},
		"invalid remaining":        {`"ref":"lab-a"`, `"ref":"lab-a","min_remaining_ms":0`},
		"oversize weight":          {`"price": 0.4`, `"price": 1.1`},
		"wrong sum":                {`"load": 0.1`, `"load": 0`},
		"negative weight":          {`"risk": 0.2, "load": 0.1`, `"risk": 0.4, "load": -0.1`},
		"bad ratio":                {"0.05", "1.1"},
		"missing price":            {`"input_nanos_per_million":2000000000,`, ""},
		"negative price":           {"8000000000", "-1"},
		"overflow":                 {"8192", "9223372036854775807"},
		"currency":                 {"USD", "EUR"},
		"expiry":                   {"2030", "2028"},
		"unknown book on disabled": {`"test/key-b","region":"lab","features":["text","stream"],"price_version":"lab-1"`, `"test/key-b","region":"lab","features":["text","stream"],"price_version":"unknown"`},
		"duplicate book":           {`"price_books": [`, `"price_books": [{"version":"lab-1","currency":"USD","input_nanos_per_million":1,"output_nanos_per_million":1,"valid_until":"2030-01-01T00:00:00Z"},`},
		"duplicate deployment":     {"lab-b", "lab-a"},
		"capacity":                 {"8192", "1024"},
		"attempts":                 {`"max_attempts_per_request": 1`, `"max_attempts_per_request": 3`},
		"unknown capability":       {`"text"`, `"video"`},
		"region":                   {`["lab"]`, `["lab","lab"]`},
		"timeout":                  {"120000", "50"},
		"buffer":                   {"65536", "300000"},
		"adapter":                  {"anthropic", "other"},
		"domain":                   {"first.invalid", "first.invalid.example.org"},
		"url user info":            {"first.invalid", "user@first.invalid"},
		"credential":               {"test/key-a", "untrusted"},
		"environment":              {"test-only", "other"},
		"early data":               {`"early_data":false`, `"early_data":true`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := config.Parse(replace(t, b, tc[0], tc[1]), "test-only", now); err == nil {
				t.Fatal("unexpected success")
			}
		})
	}
	if _, err := config.Parse(replace(t, b, "8192", "5000000000000000"), "test-only", now); !errors.Is(err, pricing.ErrOverflow) {
		t.Fatal("cost overflow not detected", err)
	}
	for _, data := range [][]byte{nil, append(bytes.Clone(b), '0'), make([]byte, config.MaxBytes+1)} {
		if _, err := config.Parse(data, "test-only", now); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	if _, err := config.NewStore("production", testclock.New(now)); err == nil {
		t.Fatal("uncontrolled environment")
	}
	if _, err := config.Parse(b, "production", now); err == nil {
		t.Fatal("file authorized its own environment")
	}
}

func TestV32ConcurrentReadersRollbackAndOwnership(t *testing.T) {
	store, err := config.NewStore("test-only", testclock.New(now))
	if err != nil {
		t.Fatal(err)
	}
	base := example(t)
	next := replace(t, base, "mock-0001", "mock-0002")
	next = replace(t, next, "fake-text-a", "other")
	if err := store.Publish(base); err != nil {
		t.Fatal(err)
	}
	pinned := store.Current()
	clear(base)
	pinned.Deployments()[0].Enabled = false
	pinned.Domain().Candidates()[0].Price.Version = "changed"
	if !pinned.Deployments()[0].Enabled || pinned.Domain().Candidates()[0].Price.Version != "lab-1" {
		t.Fatal("mutable configuration")
	}

	ready := make(chan struct{}, 8)
	start := make(chan struct{})
	done := make(chan bool, 8)
	for range 8 {
		go func() {
			before := store.Current()
			ready <- struct{}{}
			<-start
			for range 1000 {
				s := store.Current()
				version, model := s.Domain().Policy().Version, s.Domain().Candidates()[0].Model
				if !(version == "mock-0001" && model == "fake-text-a" || version == "mock-0002" && model == "other") ||
					before.Domain().Policy().Version != "mock-0001" {
					done <- false
					return
				}
			}
			done <- true
		}()
	}
	for range 8 {
		<-ready
	}
	close(start)
	err = store.Publish(next)
	for range 8 {
		if !<-done {
			t.Error("torn snapshot")
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	current := store.Current()
	rollback := replace(t, example(t), "mock-0001", "mock-0003")
	for _, data := range [][]byte{example(t), next, replace(t, rollback, "8000000000", "1")} {
		if store.Publish(data) == nil || store.Current() != current || store.Previous() != pinned {
			t.Fatal("reused configuration or price version")
		}
	}
	if err := store.Publish(rollback); err != nil || store.Previous() != current || store.Current().Domain().Candidates()[0].Model != "fake-text-a" {
		t.Fatal("rollback under new version failed", err)
	}
}

func TestDomainViewCannotReplaceLivePolicy(t *testing.T) {
	store, err := config.NewStore("test-only", testclock.New(now))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Publish(example(t)); err != nil {
		t.Fatal(err)
	}
	view := store.Current().Domain()
	*view = domain.Snapshot{}
	if store.Current().Domain().Policy().Version != "mock-0001" {
		t.Fatal("domain view allowed replacement of live policy")
	}
}
