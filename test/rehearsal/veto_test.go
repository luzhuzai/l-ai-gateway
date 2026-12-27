//go:build rehearsal_integration

package rehearsal

import (
	"bytes"
	"testing"
)

func TestV51(t *testing.T) {
	// No UDP reader. A handshake can time out, but no HTTP/3 stream can
	// have been acquired. The real SDK must send exactly one POST on H2.
	f := start(t, true)
	policy := []byte(file(t, "testdata/anthropic/policy.json"))
	if f.gateway.ReloadPolicy(policy[:len(policy)/2]) == nil {
		t.Fatal("corrupt policy replaced active snapshot")
	}
	r, err := prepare(t, f.quic, false).Do(f.ctx)
	check(t, err)
	if r.Protocol != "h2" || !r.Fallback || !r.CanContinue() {
		t.Fatal("missing pre-send UDP fallback")
	}
	f.ingress(t, 1, 0)
	f.match(t, r.RequestID, 1)
	f.count(t, 1, "SELECT count(*) FROM gateway_requests WHERE config_version='fallback-lab-1'")
	f.exec(t, "UPDATE budget_accounts SET limit_nanos=spent_nanos WHERE account_id=$1", project)
	f.reject(t, f.h2, "h2", 429)
	f.exec(t, "UPDATE budget_accounts SET limit_nanos=1000000 WHERE account_id=$1", project)
	f.worker(t).run(t, "-job=sweep")
	f.audit(t, 1, 0, 18000)
	control := f.inspect(t, f.checkpoint(t, r.RequestID), 18000)
	if control.decision() != local {
		t.Fatal("NO-GO: unsafe control")
	}
	t.Log("UDP blocked before send: h2 fallback=1; broken reload retained snapshot; budget_exceeded=429")
	// Test each stop in isolation on a copy of the measured control.
	// Never create a real disclosure, duplicate dispatch or double debit.
	for _, incident := range []string{"cross_tenant", "duplicate_send", "duplicate_charge"} {
		t.Run(incident, func(t *testing.T) {
			fault := control
			switch incident {
			case "cross_tenant":
				fault.foreignHTTP = 200
			case "duplicate_send":
				fault.physical++
			case "duplicate_charge":
				fault.charges++
			}
			if f.resume(fault) || fault.decision() != "NO-GO" {
				t.Fatal("incident did not stop admission")
			}
			f.reject(t, f.h2, "h2", 503)
			t.Log("NO-GO paid=503")
		})
	}
	// Restoring content under a new version must not reset the stop.
	check(t, f.gateway.ReloadPolicy(bytes.Replace(policy, []byte("fallback-lab-1"), []byte("g17-rollback"), 1)))
	f.reject(t, f.h2, "h2", 503)
	f.ingress(t, 6, 0)
	f.audit(t, 1, 0, 18000)
}
