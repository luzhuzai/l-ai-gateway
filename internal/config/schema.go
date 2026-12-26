// Package config validates and publishes offline, test-only routing policies.
// The caller supplies the trusted environment independently of the file.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

const MaxBytes = 1 << 20

type Limits struct {
	InputBytes         int `json:"input_bytes"`
	StreamEventBytes   int `json:"stream_event_bytes"`
	WorkingBufferBytes int `json:"working_buffer_bytes"`
	QueueMS            int `json:"queue_ms"`
	ConnectMS          int `json:"connect_ms"`
	FirstContentMS     int `json:"first_content_ms"`
	ProgressMS         int `json:"progress_ms"`
	PerWriteMS         int `json:"per_write_ms"`
	RequestMS          int `json:"request_ms"`
	FinalizeMS         int `json:"finalize_ms"`
}

type Weights struct {
	Price float64 `json:"price"`
	TTFT  float64 `json:"ttft"`
	Risk  float64 `json:"risk"`
	Load  float64 `json:"load"`
}

type Score struct {
	Weights          Weights      `json:"weights"`
	TargetNanos      domain.Nanos `json:"target_nanos"`
	TargetTTFTMS     int          `json:"target_ttft_ms"`
	TargetErrorRatio float64      `json:"target_error_ratio"`
}

type Breaker struct {
	WindowMS     int     `json:"window_ms"`
	MinSamples   int     `json:"min_samples"`
	FailureRatio float64 `json:"failure_ratio"`
	OpenMS       int     `json:"open_ms"`
	Successes    int     `json:"successes"`
}

type policyFile struct {
	Version       string           `json:"version"`
	Environment   string           `json:"environment"`
	Alias         string           `json:"alias"`
	Regions       []string         `json:"allowed_regions"`
	Capabilities  []string         `json:"allowed_capabilities"`
	CrossProvider *bool            `json:"cross_provider_opt_in"`
	MaxAttempts   int32            `json:"max_attempts_per_request"`
	Limits        Limits           `json:"limits"`
	Score         Score            `json:"score"`
	Breaker       Breaker          `json:"breaker"`
	Prices        []priceFile      `json:"price_books"`
	Deployments   []deploymentFile `json:"deployments"`
	HTTP3         struct {
		Enabled   *bool `json:"enabled"`
		Advertise *bool `json:"advertise"`
		EarlyData *bool `json:"early_data"`
	} `json:"http3"`
}

type priceFile struct {
	Version    string        `json:"version"`
	Currency   string        `json:"currency"`
	Input      *domain.Nanos `json:"input_nanos_per_million"`
	Output     *domain.Nanos `json:"output_nanos_per_million"`
	ValidUntil time.Time     `json:"valid_until"`
}

type deploymentFile struct {
	Ref             string   `json:"ref"`
	Enabled         *bool    `json:"enabled"`
	Adapter         string   `json:"adapter"`
	Model           string   `json:"model"`
	BaseURL         string   `json:"base_url"`
	CredentialRef   string   `json:"credential_ref"`
	Region          string   `json:"region"`
	Features        []string `json:"features"`
	PriceVersion    string   `json:"price_version"`
	ContextTokens   int64    `json:"context_tokens"`
	MaxOutputTokens int64    `json:"max_output_tokens"`
	Priority        int      `json:"priority"`
	ZeroRetention   bool     `json:"zero_retention"`
	MinRemainingMS  *int     `json:"min_remaining_ms"`
	MaxConcurrent   *int     `json:"max_concurrent"`
}

var fieldName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// encoding/json merges duplicate keys, accepts case variants and silently
// treats null as a missing scalar. Check decoded keys before typed decoding.
func checkValue(d *json.Decoder, depth int) bool {
	if depth > 5 {
		return false
	}
	v, err := d.Token()
	if err != nil || v == nil {
		return false
	}
	delim, ok := v.(json.Delim)
	if !ok {
		return true
	}
	seen := make(map[string]bool)
	for n := 0; d.More(); n++ {
		if n >= 128 {
			return false
		}
		if delim == '{' {
			k, err := d.Token()
			key, ok := k.(string)
			if err != nil || !ok || !fieldName.MatchString(key) || seen[key] {
				return false
			}
			seen[key] = true
		}
		if !checkValue(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

func decode(data []byte, f *policyFile) error {
	if len(data) > MaxBytes || !utf8.Valid(data) {
		return errors.New("policy: invalid size or encoding")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if !checkValue(d, 0) {
		return errors.New("policy: invalid JSON, duplicate field or limit exceeded")
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("policy: trailing data")
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(f); err != nil {
		// Parser errors may include untrusted values or field names.
		return errors.New("policy: unknown field or invalid type")
	}
	return nil
}
