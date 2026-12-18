package domain

import (
	"slices"
	"time"
)

// IDs are distinct UUID strings. The ingress and storage adapters validate
// wire syntax. Only authenticated data may populate Principal.
type (
	TenantID    string
	ProjectID   string
	PrincipalID string
	TaskID      string
	StepID      string
	RequestID   string
	AttemptID   string
	AccountID   string
	EventID     string
	Digest      [32]byte
	Nanos       int64 // USD, 1e-9
	Operation   string
	Role        string
)

const (
	ChatCompletions Operation = "chat.completions"
	TasksCreate     Operation = "tasks.create"
	TasksCancel     Operation = "tasks.cancel"

	System    Role = "system"
	User      Role = "user"
	Assistant Role = "assistant"
)

type Principal struct {
	Tenant  TenantID
	Project ProjectID
	ID      PrincipalID
}

func (p Principal) Valid() bool {
	return p.Tenant != "" && p.Project != "" && p.ID != ""
}

// TaskRef is empty for standalone chat. Governance requests have only Task.
type TaskRef struct {
	Task TaskID
	Step StepID
}

func (r TaskRef) ValidFor(op Operation) bool {
	switch op {
	case ChatCompletions:
		return (r.Task == "") == (r.Step == "")
	case TasksCreate, TasksCancel:
		return r.Task != "" && r.Step == ""
	}
	return false
}

// Request is the persistable identity of a logical operation, without content.
type Request struct {
	ID                RequestID
	Principal         Principal
	Operation         Operation
	Ref               TaskRef
	KeyHMAC, BodyHMAC Digest
	ConfigVersion     string
	Deadline          time.Time
}

type Message struct {
	Role    Role
	Content string
}

type Capabilities struct {
	Text, Stream bool
}

// Intent and its messages are read-only and transient.
type Intent struct {
	Request             Request
	Model               string
	Messages            []Message
	Required            Capabilities
	MaxCompletionTokens int64
}

// The initial text price book has two mutually exclusive token dimensions.
// Unsupported dimensions require a contract extension before admission.
type PriceBook struct {
	Version                           string
	ValidUntil                        time.Time
	InputPerMillion, OutputPerMillion Nanos
	Fixed, Minimum                    Nanos
}

type Usage struct {
	PromptTokens, CompletionTokens, TotalTokens int64
}

type Candidate struct {
	Provider, Deployment, Model, Region string
	Features                            Capabilities
	ContextTokens, MaxOutputTokens      int64
	Price                               PriceBook
	RejectReason                        Reason
}

type Policy struct {
	Version, Alias string
	MaxAttempts    int32
	CrossProvider  bool
}

// Snapshot copies both on input and output. Candidate contains only values.
type Snapshot struct {
	policy     Policy
	candidates []Candidate
}

func NewSnapshot(policy Policy, candidates []Candidate) *Snapshot {
	return &Snapshot{policy: policy, candidates: slices.Clone(candidates)}
}

func (s *Snapshot) Policy() Policy          { return s.policy }
func (s *Snapshot) Candidates() []Candidate { return slices.Clone(s.candidates) }

type Reservation struct {
	Request       Request
	AttemptID     AttemptID
	Number        int32
	Candidate     Candidate
	ReservedNanos Nanos
}

// Lease is compared with the stored reservation before any conditional write.
// Possession of a lease is not permission to call a provider.
type Lease struct {
	Principal     Principal
	RequestID     RequestID
	AttemptID     AttemptID
	Number        int32
	ReservedNanos Nanos
	PriceVersion  string
	Deadline      time.Time
}

type Attempt struct {
	Lease     Lease
	Candidate Candidate
}

// Outcome separates provider execution from downstream delivery and accounting.
// RequestStatus remains RUNNING only when another attempt is authorized.
type Outcome struct {
	Lease                                      Lease
	Status                                     AttemptStatus
	RequestStatus                              RequestStatus
	ProviderRequestID                          string
	Committed, DeliveryFailed, CancelRequested bool
	Reason                                     Reason
	Evidence                                   Evidence
}

// RequestState contains only fields safe for an authorized status lookup.
type RequestState struct {
	ID        RequestID
	Operation Operation
	Ref       TaskRef
	Status    RequestStatus
	Attempts  []AttemptState
}

type AttemptState struct {
	ID            AttemptID
	Status        AttemptStatus
	Billing       Billing
	ReservedNanos Nanos
	Usage         *Usage
}

// EarliestDeadline never extends the mandatory server deadline. Zero optional
// deadlines mean absent. A zero server deadline remains expired.
func EarliestDeadline(server, caller, task time.Time) time.Time {
	for _, d := range []time.Time{caller, task} {
		if !d.IsZero() && d.Before(server) {
			server = d
		}
	}
	return server
}
