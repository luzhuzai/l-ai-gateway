//go:build parity_integration

package parity_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/luzhuzai/l-ai-gateway/internal/domain"
	"github.com/luzhuzai/l-ai-gateway/internal/task"
)

func capture(t *testing.T) *bytes.Buffer {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &logs
}

func secondary(raw []byte) []byte {
	v := bytes.Replace(raw, []byte("fallback-lab-1"), []byte("lab-next"), 1)
	return bytes.Replace(v, []byte(`"enabled":true`), []byte(`"enabled":false`), 1)
}

func TestV43(t *testing.T) {
	logs := capture(t)
	f := setup(t, false)
	traces := make(chan string, 64)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil || !json.Valid(data) {
			t.Error("invalid trace")
		}
		select {
		case traces <- string(data):
		default:
			t.Error("unexpected trace volume")
		}
		w.WriteHeader(204)
	}))
	t.Cleanup(collector.Close)
	f.cfg.Observability.TraceURL = collector.URL
	f.cfg.Messages.Policy = secondary(f.cfg.Messages.Policy)
	n := f.start(t)
	var ids []string
	for _, p := range []int{2, 3} {
		key := strconv.Itoa(p)
		v := n.want(t, p, chat, key, input, "", 200, "")
		if !bytes.Contains(v.data, []byte("probe-reply")) || bytes.Count(v.data, []byte("[DONE]")) != 1 {
			t.Fatal("authorized reply missing")
		}
		ids = append(ids, v.id)
		n.want(t, p, chat, key, input, "", 409, "request_exists")
		n.want(t, p, chat, key+"bad", input+"probe-invalid", "", 400, "invalid_request")
		read(n.open(p, chat, key, input, "", "probe-unauthorized")).expect(t, 401, "unauthorized")
		read(n.open(p, "/gw/v1/requests/"+v.id, "", "", "", f.foreign)).expect(t, 404, "not_found")
		n.want(t, p, "/gw/v1/requests/"+v.id, "", "", "", 200, "")
		n.want(t, p, "/metrics", "", "", "", 404, "not_found")
		n.want(t, p, "/debug/pprof/block", "", "", "", 404, "not_found")
	}
	var exported strings.Builder
	correlations := map[string]string{}
	attempts := 0
	for range 18 {
		select {
		case raw := <-traces:
			exported.WriteString(raw)
			var e map[string]any
			check(t, json.Unmarshal([]byte(raw), &e))
			id, _ := e["request_id"].(string)
			trace, _ := e["trace_id"].(string)
			if id == "" || len(trace) != 32 || correlations[id] != "" && correlations[id] != trace {
				t.Fatal("broken trace correlation")
			}
			correlations[id] = trace
			if e["name"] == "gateway.attempt" {
				attempts++
				if e["attempt_id"] == nil || e["provider_id_hash"] == nil || e["config_version"] != "lab-next" {
					t.Fatal("incomplete attempt trace")
				}
			}
		case <-f.ctx.Done():
			t.Fatal("missing trace")
		}
	}
	metrics := n.metrics(t)
	f.audit(t, 0, 2, 0, 0)
	if len(correlations) != 16 || attempts != 2 {
		t.Fatal("missing span")
	}
	for _, id := range ids {
		if correlations[id] == "" || !strings.Contains(logs.String(), correlations[id]) || strings.Contains(metrics, id) {
			t.Fatal("missing log or ID in metrics")
		}
	}
	for _, probe := range []string{"probe-", f.token, f.foreign, f.admin, tenant, project, subject, step, "chat-standard", "fake-text", "usage_counts", "nanos", "authorization", "idempotency-key"} {
		if strings.Contains(strings.ToLower(logs.String()+metrics+exported.String()), strings.ToLower(probe)) {
			t.Fatal("probe or forbidden attribute in telemetry")
		}
	}
	for _, want := range []string{"gw_provider_first_content_seconds_count", "gw_flush_seconds_count", "gw_ledger_seconds_count", "gw_queue_seconds_count", `stage="pool_acquire"`, "gw_first_write_seconds_count", "gw_audit_up 1", "gw_attempts_total", "gw_requests_total", `protocol="h2"`, `protocol="h3"`, "gw_stream_buffer_bytes 0"} {
		if !strings.Contains(metrics, want) {
			t.Fatal("missing", want)
		}
	}
	t.Log("verified ALPN h2+h3, 16 requests, 2 correlated attempts, probes absent")
}

func TestV44(t *testing.T) {
	logs := capture(t)
	f := setup(t, true)
	nodes := []*node{f.start(t), f.start(t)}
	var ids, requests []string
	var streams []*http.Response
	for i, n := range nodes {
		body, err := json.Marshal(task.Spec{BudgetNanos: 500000, DeadlineAt: time.Now().Add(time.Minute), MaxSteps: 2, MaxParallel: 1, MaxAttempts: 2})
		check(t, err)
		v := n.want(t, 2+i, tasks, "create"+strconv.Itoa(i), string(body), "", 201, "")
		var state task.State
		check(t, json.Unmarshal(v.data, &state))
		id := string(state.ID)
		ids = append(ids, id)
		resp, err := n.open(2+i, chat, "run"+strconv.Itoa(i), input, id, n.token)
		check(t, err)
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("stream status %d", resp.StatusCode)
		}
		streams = append(streams, resp)
		requests = append(requests, resp.Header.Get("X-Request-Id"))
	}
	f.count(t, 2, "SELECT count(*) FROM attempts WHERE status='STREAMING' AND billing_status='HELD'")
	// Neither replica handles cancellation for its own stream. Race the
	// two task transactions against publication with both providers live.
	deny := bytes.Replace(f.cfg.Messages.Policy, []byte("fallback-lab-1"), []byte("deny-stream"), 1)
	deny = bytes.Replace(deny, []byte(`["text", "stream"]`), []byte(`["text"]`), 1)
	begin := make(chan struct{})
	reloaded := make(chan error, 2)
	cancelled := make(chan result, 2)
	for i, n := range nodes {
		go func() { <-begin; reloaded <- n.s.ReloadPolicy(deny) }()
		go func() {
			<-begin
			cancelled <- read(n.open(2+i, tasks+"/"+ids[1-i]+"/cancel", "cancel"+strconv.Itoa(i), "", "", n.token))
		}()
	}
	close(begin)
	for range nodes {
		check(t, <-reloaded)
		(<-cancelled).expect(t, 202, "")
	}
	for i, resp := range streams {
		v := read(resp, nil).expect(t, 200, "")
		if !bytes.Contains(v.data, []byte("data:")) || bytes.Contains(v.data, []byte("[DONE]")) {
			t.Fatal("bad interrupted stream")
		}
		select {
		case e := <-f.finished:
			if e.Outcome != "cancelled" || e.Sent != 1 {
				t.Fatal("upstream was not stopped at barrier")
			}
		case <-f.ctx.Done():
			t.Fatal("cancellation not propagated")
		}
		n := nodes[1-i]
		v = n.want(t, 3-i, tasks+"/"+ids[i], "", "", "", 200, "")
		var st task.State
		check(t, json.Unmarshal(v.data, &st))
		if st.Status != domain.TaskCancelled || st.CurrentParallel != 0 {
			t.Fatal("task did not drain")
		}
		v = n.want(t, 3-i, "/gw/v1/requests/"+requests[i], "", "", "", 200, "")
		if !bytes.Contains(v.data, []byte(`"billing_status":"PENDING"`)) {
			t.Fatal("lost pending hold")
		}
	}
	for _, n := range nodes {
		if err := n.s.ReloadPolicy(f.cfg.Messages.Policy); err == nil {
			t.Fatal("reused old version")
		}
		for _, p := range []int{2, 3} {
			n.want(t, p, chat, "denied", input, "", 403, "forbidden")
			n.want(t, p, chat, "used", input, ids[0], 409, "step_conflict")
			read(n.openStep(p, chat, "closed", strings.Replace(input, "true", "false", 1), ids[0], "00000000-0000-4000-8000-000000000006", n.token)).expect(t, 409, "task_closed")
		}
		check(t, n.s.ReloadPolicy(secondary(f.cfg.Messages.Policy)))
	}
	for i, n := range nodes {
		v := n.want(t, i+2, chat, "new"+strconv.Itoa(i), input, "", 200, "")
		if bytes.Count(v.data, []byte("[DONE]")) != 1 {
			t.Fatal("new route incomplete")
		}
		m := n.metrics(t)
		for _, signal := range []string{"gw_audit_up 1", "gw_pending_attempts 2", "gw_pending_oldest_seconds ", "gw_reconciliation_diff_total 0"} {
			if !strings.Contains(m, signal) {
				t.Fatal("missing", signal)
			}
		}
		if !strings.Contains(m, `gw_cancel_seconds_count{stage="upstream_return"} 1`) || !strings.Contains(m, fmt.Sprintf(`gw_active_streams{protocol="h%d"} 0`, i+2)) {
			t.Fatal("missing cancel or drain metric")
		}
	}
	f.audit(t, 2, 2, 2, 2)
	f.count(t, 2, `SELECT count(*) FROM gateway_requests JOIN attempts USING(request_id) WHERE config_version='fallback-lab-1' AND provider_ref='lab-a' AND billing_status='PENDING'`)
	f.count(t, 2, `SELECT count(*) FROM gateway_requests JOIN attempts USING(request_id) WHERE config_version='lab-next' AND provider_ref='lab-b' AND billing_status='SETTLED'`)
	f.count(t, 2, `SELECT count(*) FROM gateway_requests WHERE api_operation='tasks.cancel' AND config_version IN ('fallback-lab-1','deny-stream')`)
	for _, v := range []string{"fallback-lab-1", "deny-stream", "lab-next"} {
		if !strings.Contains(logs.String(), v) {
			t.Fatal("version missing", v)
		}
	}
	t.Log("verified ALPN h2+h3 on both replicas, 2 remote cancellations, 4 policy, 4 step and 4 task rejections")
}

func TestV45(t *testing.T) {
	f := setup(t, false)
	down := make(chan string, 2)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			t.Error("failed metric submission")
		}
		select {
		case down <- string(data):
		default:
		}
		w.WriteHeader(503)
	}))
	t.Cleanup(collector.Close)
	f.cfg.Observability.MetricsURL = collector.URL
	n := f.start(t)
	wait := func() string {
		t.Helper()
		select {
		case m := <-down:
			return m
		case <-f.ctx.Done():
			t.Fatal("missing failed push")
			return ""
		}
	}
	wait()
	for i := range 12 {
		n.want(t, 2+i%2, chat, "send"+strconv.Itoa(i), input, "", 200, "")
	}
	pushed := wait()
	if !strings.Contains(pushed, "gw_attempts_total") || strings.Contains(pushed, "probe-") {
		t.Fatal("invalid push")
	}
	m := n.metrics(t)
	for _, key := range []string{"gw_telemetry_errors_total", "gw_telemetry_dropped_total"} {
		if !strings.Contains(m, key+" ") || strings.Contains(m, key+" 0\n") {
			t.Fatal("invisible exporter failure")
		}
	}
	for _, p := range []int{2, 3} {
		if !strings.Contains(m, fmt.Sprintf(`gw_active_streams{protocol="h%d"} 0`, p)) {
			t.Fatal("live streams remained")
		}
	}
	f.audit(t, 12, 0, 0, 0)
	t.Log("verified ALPN h2+h3, metric HTTP 503, local drop and error counters advanced")
}

// Removing audit privileges must not fall back to the gateway's pool, hide
// missing readings behind a zero age, or affect readiness.
func TestAuditIsolation(t *testing.T) {
	f := setup(t, false)
	f.cfg.Observability.AuditDatabaseURL = f.cfg.DatabaseURL
	denied := f.start(t)
	m := denied.metrics(t)
	if !strings.Contains(m, "gw_audit_up 0\n") || strings.Contains(m, "gw_pending_oldest_seconds") {
		t.Fatal("missing privileges reported as clean audit")
	}
	denied.want(t, 3, "/readyz", "", "", "", 200, "")
	// Isolated synthetic mismatch with no posting. Only the owner may
	// prepare the fixture. The monitoring path must not repair it.
	f.exec(t, `INSERT INTO budget_accounts(account_id,tenant_id,limit_nanos,held_nanos) VALUES ($1,$1,10,1)`, other)
	f.cfg.Observability.AuditDatabaseURL = f.auditURL
	allowed := f.start(t)
	m = allowed.metrics(t)
	if !strings.Contains(m, "gw_reconciliation_diff_total 1\n") || !strings.Contains(m, "gw_audit_up 1\n") || strings.Contains(m, other) {
		t.Fatal("balance difference not safely reported")
	}
	for _, stop := range f.drain {
		stop()
	}
	f.count(t, 1, "SELECT count(*) FROM budget_accounts WHERE tenant_id=$1 AND held_nanos=1", other)
	f.count(t, 0, "SELECT count(*) FROM outbox")
	if f.up.Received() != 0 || f.secondary.Load() != 0 {
		t.Fatal("audit sent a model request")
	}
}
