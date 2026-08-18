BINARY := ptd600

.PHONY: build test test-race vet fmt check

build:
	go build -o $(BINARY) ./cmd/ptd600

test:
	go test ./...

test-race:
	go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -w $$(find cmd internal -type f -name '*.go' -print)

check: test test-race vet
