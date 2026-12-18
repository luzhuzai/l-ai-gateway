// Package domain defines the transport-independent gateway contract.
package domain

import (
	"errors"
	"fmt"
	"slices"
)

type (
	TaskStatus    string
	RequestStatus string
	AttemptStatus string
	BillingStatus string
)

const (
	Active        TaskStatus = "ACTIVE"
	Cancelling    TaskStatus = "CANCELLING"
	TaskCancelled TaskStatus = "CANCELLED"
	Expired       TaskStatus = "EXPIRED"
	Completed     TaskStatus = "COMPLETED" // Reserved for a future completion API.

	Accepted         RequestStatus = "ACCEPTED"
	Running          RequestStatus = "RUNNING"
	RequestSucceeded RequestStatus = "SUCCEEDED"
	RequestFailed    RequestStatus = "FAILED"
	RequestCancelled RequestStatus = "CANCELLED"
	RequestUnknown   RequestStatus = "UNKNOWN"

	Reserved         AttemptStatus = "RESERVED"
	Sending          AttemptStatus = "SENDING"
	Streaming        AttemptStatus = "STREAMING"
	AttemptSucceeded AttemptStatus = "SUCCEEDED"
	AttemptFailed    AttemptStatus = "FAILED"
	AttemptCancelled AttemptStatus = "CANCELLED"
	AttemptUnknown   AttemptStatus = "UNKNOWN"

	Held     BillingStatus = "HELD"
	Settled  BillingStatus = "SETTLED"
	Released BillingStatus = "RELEASED"
	Pending  BillingStatus = "PENDING"
)

var ErrInvalidTransition = errors.New("invalid state transition")

// A transition checks an edge. The ledger must also compare the stored source
// state atomically. In particular this function alone never authorizes a send.
func transition[S ~string](from, to S, allowed ...S) error {
	if slices.Contains(allowed, to) {
		return nil
	}
	return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
}

func (s TaskStatus) Transition(to TaskStatus) error {
	switch s {
	case Active:
		return transition(s, to, Cancelling, TaskCancelled, Expired)
	case Cancelling:
		return transition(s, to, TaskCancelled)
	}
	return transition(s, to)
}

func (s RequestStatus) Transition(to RequestStatus) error {
	switch s {
	case Accepted:
		// Governance operations can complete without a model attempt.
		return transition(s, to, Running, RequestSucceeded, RequestFailed, RequestCancelled)
	case Running:
		return transition(s, to, RequestSucceeded, RequestFailed, RequestCancelled, RequestUnknown)
	}
	return transition(s, to)
}

func (s AttemptStatus) Transition(to AttemptStatus) error {
	switch s {
	case Reserved:
		return transition(s, to, Sending, AttemptFailed, AttemptCancelled)
	case Sending:
		return transition(s, to, Streaming, AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown)
	case Streaming:
		return transition(s, to, AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown)
	}
	return transition(s, to)
}

func (s BillingStatus) Transition(to BillingStatus) error {
	switch s {
	case Held:
		return transition(s, to, Settled, Released, Pending)
	case Pending:
		return transition(s, to, Settled, Released)
	}
	return transition(s, to)
}

// ValidPair mirrors the attempts CHECK constraint. Evidence must additionally
// justify transitions to a final billing status.
func (s AttemptStatus) ValidPair(b BillingStatus) bool {
	switch s {
	case Reserved, Sending, Streaming:
		return b == Held
	case AttemptSucceeded, AttemptFailed, AttemptCancelled, AttemptUnknown:
		return b == Settled || b == Released || b == Pending
	}
	return false
}
