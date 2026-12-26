package routing

import "github.com/luzhuzai/l-ai-gateway/internal/domain"

// Reason is an internal, bounded diagnostic. Only the coarser domain error
// crosses the HTTP boundary.
type Reason string

const (
	RegionDenied            Reason = "region_denied"
	RetentionDenied         Reason = "retention_denied"
	CapabilityDenied        Reason = "capability_denied"
	ModelMismatch           Reason = "model_mismatch"
	MissingText             Reason = "missing_text"
	MissingStream           Reason = "missing_stream"
	MissingTools            Reason = "missing_tools"
	MissingStructuredOutput Reason = "missing_structured_output"
	ContextLimit            Reason = "context_limit"
	OutputLimit             Reason = "output_limit"
	Incompatible            Reason = "adapter_incompatible"
	Unpriced                Reason = "unpriced"
	PriceExpired            Reason = "price_expired"
	Disabled                Reason = "disabled"
	CredentialInactive      Reason = "credential_inactive"
	CircuitOpen             Reason = "circuit_open"
	SlotsFull               Reason = "slots_full"
	Cooldown                Reason = "cooldown"
	InsufficientTime        Reason = "insufficient_time"
	InsufficientBudget      Reason = "insufficient_budget"
	CrossProviderDenied     Reason = "cross_provider_denied"
	CandidateLimit          Reason = "candidate_limit"
)

type Rejection struct {
	Deployment string
	Reason     Reason
}

// Prefer the furthest stage reached by any deployment, independent of order.
// For example, a forbidden region cannot mask a permitted route missing tools.
func (r Reason) failure() (int, domain.Reason) {
	switch r {
	case Disabled:
		// A disabled fixture cannot make a capability error transient.
		return 0, domain.Unavailable
	case RegionDenied, RetentionDenied, CapabilityDenied, CrossProviderDenied:
		return 1, domain.Forbidden
	case ModelMismatch, MissingText, MissingStream, MissingTools, MissingStructuredOutput, ContextLimit, OutputLimit, Incompatible, Unpriced:
		return 2, domain.UnsupportedCapability
	case InsufficientTime:
		return 4, domain.DeadlineExceeded
	case InsufficientBudget:
		return 5, domain.BudgetExceeded
	default:
		return 3, domain.Unavailable
	}
}

func (r Rejection) Error() string { return string(r.Reason) }
func (r Rejection) Unwrap() error {
	_, code := r.Reason.failure()
	return code
}
