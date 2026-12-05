.PHONY: generate build

generate:
	go generate ./internal/workerassets

build: generate
	go build -trimpath -o bin/svm ./cmd/svm
