export GOWORK := off

.PHONY: test race vet check fast run smoke require-pg test-ledger test-recovery
.PHONY: e2e-h2 e2e-pg e2e-udp e2e verify

# Go exits successfully for a skipped suite, or a -run pattern matching nothing.
# Keep the original output and fail closed for required integration suites.
define suite
@set -eu; out=$$(mktemp); trap 'rm -f "$$out"' EXIT; \
if ! go test -count=1 -timeout=3m -v $(1) >"$$out" 2>&1; then cat "$$out"; exit 1; fi; \
cat "$$out"; \
if grep -Eq -- '--- SKIP:|no tests to run$(if $(2),,|no test files)' "$$out" || ! grep -q '^--- PASS:' "$$out"; then \
  echo 'Required Go tests skipped or empty' >&2; exit 1; \
fi
endef

test:
	$(if $(strict),$(call suite,./... ./testdata/stream,all),go test -count=1 ./... ./testdata/stream)

race:
	$(if $(strict),$(call suite,-race ./... ./testdata/stream,all),go test -race -count=1 ./... ./testdata/stream)

vet:
	go vet ./... ./testdata/stream

check: test race vet

# The PG and UDP jobs run the remaining packages, including all tagged suites.
fast: vet
	@set -eu; packages=$$(go list ./...); \
	go test -race -count=1 $$(printf '%s\n' "$$packages" | grep -Ev '/test/(integration|e2e)/|/internal/access/h3$$') ./testdata/stream

LISTEN ?= 127.0.0.1:8080
CONFIG ?=
run:
	go build -o bin/gateway ./cmd/gateway
	exec ./bin/gateway -listen "$(LISTEN)" -config "$(CONFIG)"

smoke:
	$(call suite,-run '^TestGatewayProcess$$' ./cmd/gateway)
	@if test -n "$$TEST_DATABASE_URL"; then $(MAKE) smoke-pg; fi

.PHONY: smoke-pg
smoke-pg: require-pg
	$(call suite,-tags=h2_integration -run '^TestH2$$/^configured$$' ./test/e2e/h2)

require-pg:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL for an isolated local PostgreSQL 16 gateway_ledger_test database' >&2; exit 1; }

test-ledger: require-pg
	$(call suite,-race -tags=ledger_integration ./test/integration/ledger)

test-recovery: require-pg
	$(call suite,-race -tags=recovery_integration ./internal/recovery ./test/integration/recovery)

e2e-h2: require-pg
	$(call suite,-race -tags=h2_integration ./test/e2e/h2)

e2e-pg: require-pg
	$(call suite,-race ./test/e2e/tasks ./test/e2e/fallback)

e2e-udp: require-pg
	$(call suite,-race -tags='sdk_integration parity_integration' ./internal/access/h3 ./test/e2e/h3 ./test/e2e/sdk ./test/e2e/parity)

e2e: e2e-h2 e2e-pg e2e-udp

# In verify, also check skips in the two repository-wide runs. These
# include build-only packages such as cmd/worker with no test files.
verify: strict = 1
verify: require-pg check smoke test-ledger test-recovery e2e bench-window bench-audit

.PHONY: bench-smoke bench-pg bench-window bench-audit
bench-smoke:
	@go run ./bench -seed=31 -n=8 -rps=30 -cancel=50

bench-pg: require-pg
	@go run ./bench -pg -probe -seed=31 -n=16 -rps=120 -slots=4 -pool=2 -tenants=4 -cancel=50

bench-window: require-pg
	$(call suite,-tags=bench_integration -run '^TestV46StreamCredit$$' ./bench)

bench-audit: require-pg
	$(call suite,-tags=bench_integration -run '^TestBenchAudit$$' ./bench)
	@python3 bench/test_check.py

.PHONY: rehearse-local
rehearse-local:
	@sh deploy/rehearsal/local.sh
