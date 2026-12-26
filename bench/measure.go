// Command bench runs isolated, synthetic gateway comparisons. All durations in JSON are nanoseconds.
package main

import (
	"context"
	"errors"
	"slices"
	"time"

	sdk "github.com/luzhuzai/l-ai-gateway/sdk/go"
)

// Each planned arrival gets exactly one row, even if no worker was available.
// GatewayArrival uses the gateway's monotonic launch barrier. All other
// offsets are relative to the load worker's own later monotonic start.
type sample struct {
	RequestID                                 string           `json:",omitempty"` // private load pipe only
	PhysicalNumber                            int              `json:",omitempty"`
	UpstreamOutcome                           string           `json:",omitempty"`
	Attempt                                   *attemptEvidence `json:",omitempty"`
	ClientCancelled                           bool
	Planned                                   time.Duration
	Started                                   *time.Duration `json:",omitempty"`
	TransportWritten                          *time.Duration `json:",omitempty"`
	GatewayArrival                            *time.Duration `json:",omitempty"`
	Tenant                                    int
	CancelPlanned                             bool
	Outcome                                   string
	Status                                    int            `json:",omitempty"`
	Protocol                                  string         `json:",omitempty"`
	Fallback                                  bool           `json:",omitempty"`
	HeadersAfter, TTFT, ScheduledTTFT, MaxGap *time.Duration `json:",omitempty"`
	Elapsed                                   time.Duration
	Events                                    int
}

type distribution struct {
	Count         int
	P50, P95, Max time.Duration
	P99           *time.Duration `json:",omitempty"`
}

func dist(values []time.Duration) distribution {
	n := len(values)
	if n == 0 {
		return distribution{}
	}
	slices.Sort(values)
	at := func(p int) time.Duration { return values[(p*n-1)/100] }
	d := distribution{Count: n, P50: at(50), P95: at(95), Max: values[n-1]}
	if n >= 10000 {
		p := at(99)
		d.P99 = &p
	}
	return d
}

type summary struct {
	Planned, Launched, Sent, Missed, Accepted                       int
	Late, Unconfirmed, ArrivalsInWindow                             int
	Completed, Rejected, Timeout, Failed                            int
	Cancelled, NoContent, Fallback, CancelPlanned, OutstandingAtEnd int
	LoadValid                                                       bool
	InvalidReason                                                   string `json:",omitempty"`
	TTFT, ScheduledTTFT, MaxGap, LaunchLag                          distribution
}

// Compare integer counts. For example, 99/101 must not be rounded up.
func onTarget(planned, sent int) bool {
	return planned > 0 && sent <= planned && sent >= planned-planned/100
}

// H2 reports successful request writes. LQUIC v0.2.0 does not.
// Seeing this exact request at the gateway before the cutoff also proves
// dispatch by that cutoff. Never infer dispatch from a final total or TTFT.
func (r sample) dispatchBound() *time.Duration {
	if r.Started == nil || *r.Started < r.Planned || r.GatewayArrival == nil || *r.GatewayArrival < *r.Started || r.Fallback {
		return nil
	}
	switch r.Protocol {
	case "h2":
		if r.TransportWritten == nil || *r.TransportWritten < *r.Started {
			return nil
		}
		return r.TransportWritten
	case "h3":
		return r.GatewayArrival
	}
	return nil
}

func summarize(rows []sample, begin, end time.Duration) summary {
	s := summary{Planned: len(rows)}
	var first, total, gap, lag []time.Duration
	for _, r := range rows {
		if r.CancelPlanned {
			s.CancelPlanned++
		}
		if r.Outcome == "missed" {
			s.Missed++
			continue
		}
		s.Launched++
		if r.GatewayArrival != nil && *r.GatewayArrival >= begin && *r.GatewayArrival < end {
			s.ArrivalsInWindow++
		}
		switch by := r.dispatchBound(); {
		case by == nil || *by < begin || *r.Started < begin:
			s.Unconfirmed++
		case *by >= end || *r.Started >= end:
			s.Late++
		default:
			s.Sent++
		}
		if r.Started != nil {
			lag = append(lag, *r.Started-r.Planned)
		}
		if r.Status == 200 {
			s.Accepted++
		}
		if r.TTFT == nil {
			s.NoContent++
		}
		if r.Fallback {
			s.Fallback++
		}
		switch r.Outcome {
		case "completed":
			if r.TTFT == nil || r.ScheduledTTFT == nil {
				s.Failed++
				continue
			}
			s.Completed++
			first = append(first, *r.TTFT)
			total = append(total, *r.ScheduledTTFT)
			if r.MaxGap != nil {
				gap = append(gap, *r.MaxGap)
			}
		case "cancelled":
			s.Cancelled++
		case "timeout":
			s.Timeout++
		case "rejected":
			s.Rejected++
		default:
			s.Failed++
		}
	}
	s.LoadValid = onTarget(s.Planned, s.Sent) && s.Unconfirmed == 0
	if s.Unconfirmed > 0 {
		s.InvalidReason = "unconfirmed_deliveries"
	} else if !s.LoadValid {
		s.InvalidReason = "under_99_percent"
	}
	s.TTFT, s.ScheduledTTFT, s.MaxGap, s.LaunchLag = dist(first), dist(total), dist(gap), dist(lag)
	return s
}

func classify(r sdk.Result, err error, cancelled, valid bool) string {
	switch {
	case r.Fallback || !valid:
		return "failed"
	case errors.Is(err, context.DeadlineExceeded) || r.HTTPStatus == 504:
		return "timeout"
	case r.HTTPStatus >= 400 && r.HTTPStatus < 500:
		return "rejected"
	case cancelled && errors.Is(err, context.Canceled) && r.TTFT != nil:
		return "cancelled"
	case err != nil || r.HTTPStatus != 200 || r.TTFT == nil || r.FinishReason != "stop" || r.Usage == nil:
		return "failed"
	default:
		return "completed"
	}
}
