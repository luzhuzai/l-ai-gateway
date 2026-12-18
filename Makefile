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
