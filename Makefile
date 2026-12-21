.PHONY: test race vet check run smoke

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

check: test race vet

LISTEN ?= 127.0.0.1:8080
CONFIG ?=
run:
	go build -o bin/gateway ./cmd/gateway
	exec ./bin/gateway -listen "$(LISTEN)" -config "$(CONFIG)"

smoke:
	go test -count=1 -v -run '^TestGatewayProcess$$' ./cmd/gateway
	if test -n "$$TEST_DATABASE_URL"; then go test -count=1 -timeout=2m -v -tags=h2_integration -run '^TestH2$$/^configured$$' ./test/e2e/h2; fi

.PHONY: test-ledger
test-ledger:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL for an isolated PostgreSQL 16 gateway_ledger_test database' >&2; exit 1; }
	go test -count=1 -timeout=2m -v -tags=ledger_integration ./test/integration/ledger

.PHONY: e2e-h2
e2e-h2:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL for an isolated PostgreSQL 16 gateway_ledger_test database' >&2; exit 1; }
	go test -count=1 -timeout=2m -v -tags=h2_integration ./test/e2e/h2

.PHONY: test-recovery
test-recovery:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL for an isolated PostgreSQL 16 gateway_ledger_test database' >&2; exit 1; }
	go test -count=1 -timeout=2m -v -tags=recovery_integration ./internal/recovery ./test/integration/recovery
