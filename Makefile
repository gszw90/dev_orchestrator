BIN := bin/dev_orchestrator

.PHONY: all build test lint generate run clean

all: generate lint test build

## build: compile the binary into bin/
build:
	go build -o $(BIN) ./cmd

## test: run all tests with the race detector
test:
	go test -race ./...

## lint: run golangci-lint (generated ent code is skipped)
lint:
	golangci-lint run ./...

## generate: regenerate ent code after editing internal/ent/schema
generate:
	go generate ./internal/ent

## run: build and start; CONFIG overrides the default config path
run: build
	./$(BIN) $(if $(CONFIG),-config $(CONFIG))

clean:
	rm -rf bin
