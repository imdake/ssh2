VERSION ?= dev
PREFIX  ?= /usr/local

.PHONY: build install test lint e2e fmt clean

build: ## bin/ssh2
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/ssh2 .

install: build
	install -d "$(DESTDIR)$(PREFIX)/bin"
	install -m 755 bin/ssh2 "$(DESTDIR)$(PREFIX)/bin/ssh2"

test:
	go test ./...

lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; echo "run: make fmt"; exit 1; }
	go vet ./...
	go run honnef.co/go/tools/cmd/staticcheck@2026.2.2 ./...

e2e: ## needs Docker, does not touch ~/.ssh or the keychain
	test/e2e/run.sh

fmt:
	gofmt -w .

clean:
	rm -rf bin dist
