GOTOOLCHAIN ?= go$(shell awk '$$1 == "go" { print $$2 }' go.mod)
export GOTOOLCHAIN

TIME_LIMIT ?= time-limit
VERSION = $(shell awk '/^\#\# \[/ {gsub(/[][]/, "", $$2); print $$2; exit}' CHANGELOG.md)

.PHONY: build install install-requirements format tidy lint test test-run test-build print-version release-assets release-check release

build:
	mkdir -p bin
	go build -ldflags '-X main.buildVersion=v$(VERSION)' -o bin/agentwatch .

install:
	go install -ldflags '-X main.buildVersion=v$(VERSION)' .

install-requirements:
	go mod download

format:
	gofmt -w .

tidy:
	go mod tidy

lint:
	go vet ./...
	test -z "$$(gofmt -l .)"
	commentcensor .
	go mod tidy -diff

test:
	$(TIME_LIMIT) 560 $(MAKE) --no-print-directory test-run

test-run:
	go test -count=1 -timeout=5m $(if $(TEST),-run '$(TEST)',) ./...

test-build:
	$(TIME_LIMIT) 560 go test -run '^$$' ./...

print-version:
	@printf '%s\n' '$(VERSION)'

release-assets:
	mkdir -p bin/release
	for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do \
		platform=$${target%/*}; architecture=$${target#*/}; \
		CGO_ENABLED=0 GOOS=$$platform GOARCH=$$architecture go build -trimpath -ldflags '-s -w -X main.buildVersion=v$(VERSION)' -o bin/release/agentwatch-$$platform-$$architecture . || exit; \
	done
	cd bin/release && shasum -a 256 agentwatch-* > SHA256SUMS
	awk '$$1 == "##" { if (found) exit; found = ($$2 == "[$(VERSION)]"); next } found { print }' CHANGELOG.md > bin/release-notes.md

release-check:
	test "$$(gh run list --workflow check.yml --branch main --commit "$$(git rev-parse HEAD)" --status success --limit 1 --json databaseId --jq length)" = 1

release: lint test
	test -z "$$(git status --porcelain)"
	git fetch origin main
	test "$$(git rev-parse HEAD)" = "$$(git rev-parse origin/main)"
	$(MAKE) --no-print-directory release-check
	git tag -a v$(VERSION) -m v$(VERSION)
	git push origin v$(VERSION)
