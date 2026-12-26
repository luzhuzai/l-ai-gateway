package app

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/luzhuzai/l-ai-gateway/internal/access/common"
	"github.com/luzhuzai/l-ai-gateway/internal/auth"
	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/engine"
	"github.com/luzhuzai/l-ai-gateway/internal/identity"
	"github.com/luzhuzai/l-ai-gateway/internal/observe"
	"github.com/luzhuzai/l-ai-gateway/internal/ports"
	"github.com/luzhuzai/l-ai-gateway/internal/provider/openai"
	"github.com/luzhuzai/l-ai-gateway/internal/store"
	"github.com/luzhuzai/l-ai-gateway/internal/stream"
)

// Config is private. Without Messages the original G03-only route is used.
type Config struct {
	Authority, CertFile, KeyFile string
	DatabaseURL                  string
	HMACKey                      []byte
	Keys                         []Grant
	UpstreamAddr, UpstreamKey    string
	FixtureEvents                int64
	Messages                     *MessagesConfig
	Observability                observe.Config
}

type Grant struct {
	Prefix                                 string
	Digest                                 []byte
	Principal                              domain.Principal
	ExpiresAt                              time.Time
	ReadRequests, RequireTask, ManageTasks bool
}

const alias = "chat-standard"

var candidate = domain.Candidate{
	Provider: "lab-a", Deployment: "lab-a", Model: "fake-text-a", Region: "lab",
	Features: domain.Capabilities{Text: true, Stream: true}, ContextTokens: 8192, MaxOutputTokens: 1024,
	Price: domain.PriceBook{Version: "lab-1", ValidUntil: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC),
		InputPerMillion: 2_000_000_000, OutputPerMillion: 8_000_000_000},
}

type staticRoute struct{ events int64 }

func (r staticRoute) Plan(ctx context.Context, in domain.Intent, s *domain.Snapshot) ([]domain.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// G03 always bills one input token and its server-configured number of
	// deltas. It ignores max_completion_tokens. Reject a cap it cannot honor.
	if in.Model != s.Policy().Alias || in.MaxCompletionTokens < r.events {
		return nil, domain.UnsupportedCapability
	}
	return s.Candidates(), nil
}

type ledger struct{ *store.Ledger }

func (l ledger) Claim(ctx context.Context, k domain.Lease) (engine.FinishFunc, error) {
	permit, err := l.BeginSendWithPermit(ctx, k)
	if err != nil {
		return nil, err
	}
	return permit.Finish, nil
}

func (l ledger) Delivery(ctx context.Context, o domain.Outcome) error {
	return l.RecordDelivery(ctx, o.Lease, store.Delivery{Committed: o.Committed, DeliveryFailed: o.DeliveryFailed,
		CancelRequested: o.CancelRequested, Reason: o.Reason})
}

func (c Config) credentials() (*auth.Store, error) {
	keys := make([]auth.Key, 0, len(c.Keys))
	for _, g := range c.Keys {
		if len(g.Digest) != sha256.Size {
			return nil, domain.InvalidRequest
		}
		keys = append(keys, auth.Key{Prefix: g.Prefix, Digest: [sha256.Size]byte(g.Digest), Principal: g.Principal,
			ExpiresAt: g.ExpiresAt, ReadRequests: g.ReadRequests, RequireTask: g.RequireTask, ManageTasks: g.ManageTasks,
			Models: []string{alias}, MaxCompletionTokens: candidate.MaxOutputTokens})
	}
	return auth.NewStore(keys)
}

func (c Config) certificate() (tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return tls.Certificate{}, domain.InvalidRequest
	}
	cert.Leaf, err = x509.ParseCertificate(cert.Certificate[0])
	host, _, splitErr := net.SplitHostPort(c.Authority)
	if splitErr != nil {
		host = c.Authority
	}
	if err != nil || cert.Leaf.VerifyHostname(host) != nil {
		return tls.Certificate{}, domain.InvalidRequest
	}
	return cert, nil
}

func (c Config) dependencies(pool *pgxpool.Pool) (Dependencies, func(), error) {
	addr, err := netip.ParseAddrPort(c.UpstreamAddr)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 ||
		c.FixtureEvents < 1 || c.FixtureEvents > candidate.MaxOutputTokens {
		return Dependencies{}, nil, domain.InvalidRequest
	}
	keys, err := c.credentials()
	if err != nil {
		return Dependencies{}, nil, err
	}
	adapter, err := openai.New(openai.Config{Endpoint: "http://" + addr.String() + "/v1/chat/completions",
		APIKey: c.UpstreamKey, Provider: candidate.Provider, Deployment: candidate.Deployment, Model: candidate.Model, Alias: alias})
	if err != nil {
		return Dependencies{}, nil, err
	}

	limits := common.DefaultLimits()
	// Admit the full 100-request idempotency burst before ledger arbitration.
	limits.MaxActive = 128
	limits.Credential.Burst = 128
	clock := ports.WallClock{}
	access := common.Config{Keys: keys, Authority: c.Authority, HMACKey: c.HMACKey, Clock: clock, NewID: identity.NewID, Limits: limits}
	policy := domain.Policy{Version: "mock-0001", Alias: alias, MaxAttempts: 1}
	e := engine.Engine{Clock: clock, NewID: identity.NewID, Authorized: common.Authorized, Ledger: ledger{store.New(pool, identity.NewID)},
		Router: staticRoute{events: c.FixtureEvents}, Snapshot: domain.NewSnapshot(policy, []domain.Candidate{candidate}), Adapter: adapter, InputMax: 1}
	d := Dependencies{Engine: e, Access: access, Budget: stream.NewBudget(64 << 20), NewSink: stream.New}
	d.version = func() string { return policy.Version }
	d.monitor, err = observe.New(c.Observability, d.Budget.Used)
	if err != nil {
		adapter.CloseIdleConnections()
		return Dependencies{}, nil, err
	}
	closeA := func() { d.monitor.Close(); adapter.CloseIdleConnections() }
	if c.Messages == nil {
		return d, closeA, nil
	}
	// An IPv4-mapped address can target the same listener as a plain IPv4
	// literal. Never send two deployments' credentials to that listener.
	other, err := netip.ParseAddrPort(c.Messages.Addr)
	if pool == nil || err != nil || other.Port() == addr.Port() && other.Addr().Unmap() == addr.Addr().Unmap() {
		closeA()
		return Dependencies{}, nil, domain.InvalidRequest
	}
	closeB, err := c.Messages.attach(&d, c.FixtureEvents)
	if err != nil {
		closeA()
		return Dependencies{}, nil, err
	}
	stop := watchGaps(pool, e.Ledger, c.Messages.Tenant, c.Messages.Project)
	return d, func() { stop(); closeB(); closeA() }, nil
}

// Verify the runtime privileges and posting/guard triggers without a paid
// probe or a write. A reachable but unmigrated database is not ready.
func checkLedger(ctx context.Context, pool *pgxpool.Pool) error {
	var ok bool
	err := pool.QueryRow(ctx, `SELECT current_setting('server_version_num')::int / 10000 = 16
 AND NOT pg_is_in_recovery() AND current_setting('transaction_read_only')='off'
 AND has_table_privilege('gateway_requests','SELECT') AND has_table_privilege('gateway_requests','INSERT')
 AND has_column_privilege('gateway_requests','status','UPDATE')
 AND has_table_privilege('tasks','SELECT') AND has_table_privilege('attempts','SELECT')
 AND has_table_privilege('attempts','INSERT')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['status','billing_status','charged_nanos','updated_at',
     'provider_request_id','usage_counts','ledger_event_id','finish_meta']) AS col
     WHERE NOT has_column_privilege('attempts',col,'UPDATE'))
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['steps_used','attempts_used','current_parallel']) AS col
     WHERE NOT has_column_privilege('tasks',col,'UPDATE'))
 AND (SELECT count(*) FROM pg_trigger WHERE tgenabled IN ('O','A') AND
 ((tgrelid='attempts'::regclass AND tgname IN ('post_attempt','guard_attempt_update')) OR
 (tgrelid='gateway_requests'::regclass AND tgname='guard_request_status')))=3`).Scan(&ok)
	if err != nil || !ok {
		return errors.New("ledger unavailable or incomplete")
	}
	return nil
}
