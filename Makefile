BIN     := bin/flagpole
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build test lint demo docker clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/flagpole

test:
	go test -race ./...

lint:
	golangci-lint run ./...

demo: build
	$(BIN) serve -demo

docker:
	docker build --build-arg VERSION=$(VERSION) -t flagpole:$(VERSION) .

clean:
	rm -rf bin dist flagpole-data
