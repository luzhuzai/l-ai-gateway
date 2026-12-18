package domain

// Reason carries a stable code, never provider text or request content.
type Reason string

func (r Reason) Error() string { return string(r) }

const (
	InvalidRequest        Reason = "invalid_request"
	PayloadTooLarge       Reason = "payload_too_large"
	UnsupportedCapability Reason = "unsupported_capability"
	Unauthorized          Reason = "unauthorized"
	Forbidden             Reason = "forbidden"
	NotFound              Reason = "not_found"
	RequestExists         Reason = "request_exists"
	TaskExists            Reason = "task_exists"
	IdempotencyConflict   Reason = "idempotency_conflict"
	StepConflict          Reason = "step_conflict"
	TaskClosed            Reason = "task_closed"
	BudgetExceeded        Reason = "budget_exceeded"
	TaskLimit             Reason = "task_limit"
	RateLimited           Reason = "rate_limited"
	UpstreamFailure       Reason = "upstream_failure"
	UpstreamInterrupted   Reason = "upstream_interrupted"
	Unavailable           Reason = "unavailable"
	DeadlineExceeded      Reason = "deadline_exceeded"
)

// Conflict is returned only after checking the caller's scope.
type Conflict struct {
	Reason    Reason
	RequestID RequestID
	TaskID    TaskID
}

func (e *Conflict) Error() string { return e.Reason.Error() }
func (e *Conflict) Unwrap() error { return e.Reason }

// Failure preserves send and cost evidence even when Open returns no stream.
type Failure struct {
	Reason            Reason
	Evidence          Evidence
	ProviderRequestID string
}

func (e *Failure) Error() string { return e.Reason.Error() }
func (e *Failure) Unwrap() error { return e.Reason }
