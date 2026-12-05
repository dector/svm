.PHONY: generate build

VERSION ?= dev
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
OUTPUT ?= bin/svm
LDFLAGS = -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BUILD_TIME)

generate:
	go generate ./internal/workerassets

build: generate
	go build -trimpath -ldflags '$(LDFLAGS)' -o '$(OUTPUT)' ./cmd/svm
