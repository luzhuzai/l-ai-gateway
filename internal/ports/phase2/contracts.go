// Package phase2 defines the additive interfaces. The v1 engine and ledger
// keep their original signatures. No transport field is an authorization proof.
package phase2

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
)

const (
	EventVersion    = 1
	ProtocolWS      = "ws.v1"
	ProtocolMCP     = "2026-07-28"
	RefreshInterval = time.Second
	MaxGrantAge     = 5 * time.Second
)

// Tx is borrowed from the existing transaction owner. Participants are trusted
// local code. No transaction control SQL, escaping references or network I/O.
type Tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type borrowed struct{ Tx }

func Borrow(tx pgx.Tx) Tx { return borrowed{tx} }

type TenantID = domain.TenantID
type UserID string
type KeyID string
type FamilyID string
type Scope struct {
	TenantID                     TenantID
	ProjectID                    domain.ProjectID
	PrincipalID                  domain.PrincipalID
	ActorID                      UserID
	AuthRevision, ContextVersion int64
}
type OwnerGuard interface {
	LastOwnedTenants(context.Context, Tx, UserID) ([]TenantID, error)
}
type Policy interface {
	Authorize(context.Context, Scope, string, string) error
}

type GrantRef struct {
	KeyID        KeyID
	FamilyID     FamilyID
	AuthRevision int64
}
type Credential []byte
type Source struct {
	Address     netip.Addr
	Environment string
}
type GrantSnapshot struct {
	Scope                                  Scope
	Ref                                    GrantRef
	CheckedAt, ExpiresAt                   time.Time
	VerifierVersion                        int
	Scopes, Models                         []string
	MaxOutputTokens                        int64
	RequireTask, ReadRequests, ManageTasks bool
}
type GrantDeadline struct{ ExpiresAt time.Time }
type CredentialDirectory interface {
	Lookup(context.Context, Credential, Source) (GrantSnapshot, error)
	CheckCurrent(context.Context, Scope, GrantRef) error
	LockCurrent(context.Context, Tx, Scope, GrantRef) (GrantDeadline, error)
}

// LockAdmission binds Claim to the immutable original grant before G25 locks
// and revalidates the complete authorization chain. G30 must still lock the
// hold and recheck deadlines with DB time before its conditional transition.
func LockAdmission(ctx context.Context, tx Tx, d CredentialDirectory, scope Scope, ref GrantRef, id domain.RequestID) (GrantDeadline, error) {
	if d == nil || tx == nil || scope.TenantID == "" || scope.ProjectID == "" || scope.PrincipalID == "" || id == "" ||
		ref.KeyID == "" || ref.FamilyID == "" || ref.AuthRevision <= 0 || scope.AuthRevision != ref.AuthRevision {
		return GrantDeadline{}, domain.Forbidden
	}
	if err := BindScope(ctx, tx, scope); err != nil {
		return GrantDeadline{}, err
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT true FROM request_admissions WHERE
 tenant_id=$1 AND project_id=$2 AND principal_id=$3 AND request_id=$4
 AND key_id=$5 AND family_id=$6 AND auth_revision=$7`, scope.TenantID, scope.ProjectID, scope.PrincipalID, id, ref.KeyID, ref.FamilyID, ref.AuthRevision).Scan(&ok)
	if err != nil {
		return GrantDeadline{}, err
	}
	deadline, err := d.LockCurrent(ctx, tx, scope, ref)
	if err != nil {
		return GrantDeadline{}, err
	}
	if deadline.ExpiresAt.IsZero() {
		return GrantDeadline{}, domain.Forbidden
	}
	return deadline, nil
}

type QuoteInput struct {
	Model                             string
	PromptTokens, MaxCompletionTokens int64
}
type PriceSnapshot struct {
	Model, ContractVersion, PriceVersion, MeterVersion, Region, TaxVersion, DiscountVersion, RoundingMode, Currency string
	UpperNanos                                                                                                      int64
	ExpiresAt                                                                                                       time.Time
}
type Quote struct {
	QuoteID     string
	Assumptions QuoteInput
	PriceSnapshot
	EstimatedMaxNanos int64
}
type Approval struct {
	ID                    string
	KeyDigest, BodyDigest [32]byte
	MaxNanos              int64
	ExpiresAt             time.Time
}
type Pricing interface {
	Quote(context.Context, Scope, QuoteInput) (Quote, error)
	LockPrice(context.Context, Tx, Scope, domain.Intent, Approval) (PriceSnapshot, error)
}

var ErrQuoteChanged = errors.New("quote_changed")

// ChatRejection is only for confirmed pre-admission rollback. Never unwrap
// ambiguous commits or joined errors into definite refusals.
func ChatRejection(err error) error {
	if err == ErrQuoteChanged {
		return domain.Forbidden
	}
	return err
}

type Admission struct {
	Scope                 Scope
	Ref                   GrantRef
	RequestID             domain.RequestID
	AttemptID             domain.AttemptID
	AttemptNo             int
	BusinessDigest        [32]byte
	Approval              Approval
	Price                 PriceSnapshot
	AccountPeriod, Origin string
	UpperNanos            int64
	ExpiresAt             time.Time
}
type HoldRef struct {
	RequestID domain.RequestID
	Revision  int64
}
type Settlement struct {
	Scope                                              Scope
	Hold                                               HoldRef
	AttemptID                                          domain.AttemptID
	EvidenceRef, Execution, Delivery, CustomerDecision string
	MeterRevision, ChargedNanos                        int64
	FinalRequest                                       bool
}
type Adjustment struct {
	Scope                                  Scope
	OriginalEntry, EvidenceRef, ApprovalID string
	Revision, DeltaNanos                   int64
}
type RetailParticipant interface {
	Reserve(context.Context, Tx, Admission) (HoldRef, error)
	Finish(context.Context, Tx, Settlement) error
	Correct(context.Context, Tx, Adjustment) error
}

// BindScope sets only transaction-local values, including on pooled connections.
func BindScope(ctx context.Context, tx Tx, s Scope) error {
	if tx == nil || s.TenantID == "" || s.ProjectID == "" || s.PrincipalID == "" {
		return domain.Forbidden
	}
	_, err := tx.Exec(ctx, `SELECT set_config('lai.tenant',$1,true),set_config('lai.project',$2,true),
 set_config('lai.principal',$3,true)`, string(s.TenantID), string(s.ProjectID), string(s.PrincipalID))
	return err
}

// LockGrantRow is the PG portion of LockCurrent. It is not a send permit.
// The caller must also enforce source, model, task, quota and policy restrictions.
func LockGrantRow(ctx context.Context, tx Tx, s Scope, ref GrantRef) (GrantDeadline, error) {
	if ref.AuthRevision <= 0 || ref.AuthRevision != s.AuthRevision || ref.KeyID == "" || ref.FamilyID == "" {
		return GrantDeadline{}, domain.Forbidden
	}
	if err := BindScope(ctx, tx, s); err != nil {
		return GrantDeadline{}, err
	}
	var out GrantDeadline
	err := tx.QueryRow(ctx, `SELECT deadline FROM lock_grant($1,$2,$3) AS deadline WHERE deadline IS NOT NULL`, ref.KeyID, ref.FamilyID, ref.AuthRevision).Scan(&out.ExpiresAt)
	return out, err
}
