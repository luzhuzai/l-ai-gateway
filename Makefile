.PHONY: test race vet check run smoke

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

vet:
	go vet ./...

check: test race vet

LISTEN ?= 127.0.0.1:8080
run:
	go build -o bin/gateway ./cmd/gateway
	exec ./bin/gateway -listen "$(LISTEN)"

smoke:
	go test -count=1 -v -run '^TestGatewayProcess$$' ./cmd/gateway

.PHONY: test-ledger
test-ledger:
	@test -n "$$TEST_DATABASE_URL" || { echo 'Set TEST_DATABASE_URL for an isolated PostgreSQL 16 gateway_ledger_test database' >&2; exit 1; }
	go test -count=1 -timeout=2m -v -tags=ledger_integration ./test/integration/ledger
