#!/bin/sh
# Run from the repository root. Do not inherit database URLs, proxy, gateway
# configuration or go test filters. Each integration test owns its own cluster.
set -eu
umask 077
out=$(mktemp -d /tmp/g17.evidence.XXXXXXXX)
log=$out/rehearsal.log
printf 'Private evidence: %s\n' "$log"
trap 'rc=$?; if [ "$rc" -ne 0 ]; then echo "NO-GO: local rehearsal incomplete (exit $rc)" | tee -a "$log" >&2; fi' EXIT

{
    git rev-parse HEAD
    GOTOOLCHAIN=local go version
    initdb --version
    pg_ctl --version
    echo 'test-only seed=31 events=2 max_completion_tokens=8'
} >"$log"
grep -Eq '^initdb .* 16\.' "$log" && grep -Eq '^pg_ctl .* 16\.' "$log" || {
    echo "PostgreSQL 16 initdb and pg_ctl required on PATH" >&2
    exit 1
}

rc=0
env -i PATH="$PATH" HOME="$HOME" GOWORK=off GOENV=off GOTOOLCHAIN=local GOPROXY=off \
    go test -mod=readonly -race -v -count=1 -timeout=3m -tags=rehearsal_integration \
    ./test/rehearsal >>"$log" 2>&1 || rc=$?
cat "$log"
[ "$rc" -eq 0 ] || exit "$rc"
if grep -Eq -- '--- SKIP:|no tests to run|no test files' "$log"; then exit 1; fi
for test in TestV49 TestV49Deadline TestV50 TestV50BetweenPolls TestV50LedgerTimeout \
    TestV50SettlementSignal TestV50Committed TestV50DeliveryPermit TestV50Delivery TestV50WAL TestV51 TestV51Veto; do
    grep -q "^--- PASS: $test " "$log" || exit 1
done
for protocol in h2 h3; do
    grep -q "PASS: TestV50BetweenPolls/$protocol " "$log" || exit 1
done
for direction in h2_to_h3 h3_to_h2; do
    grep -q "PASS: TestV50Committed/$direction " "$log" || exit 1
    for timeout in pg_first gateway_first; do
        grep -q "PASS: TestV50LedgerTimeout/$timeout/$direction " "$log" || exit 1
    done
    for fault in pg_timeout pg_restart; do
        grep -q "PASS: TestV50Delivery/$fault/$direction " "$log" || exit 1
    done
done
for position in zero padded_zero malformed; do
    grep -q "PASS: TestV50WAL/$position " "$log" || exit 1
done
for incident in cross_tenant duplicate_send duplicate_charge; do
    grep -q "PASS: TestV51/$incident " "$log" || exit 1
done
echo 'LOCAL-ONLY | release=NO-GO | NOT RUN: real upstream, approved budget, multi-host capacity, 24h soak' | tee -a "$log"
