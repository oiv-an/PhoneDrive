GO ?= go
PYTHON ?= python3
export GOCACHE := $(CURDIR)/.cache/go-build
export GOMODCACHE := $(CURDIR)/.cache/go-mod

VERSION := $(shell cat VERSION)
.PHONY: build app dmg install test test-app check audit source
build:
	mkdir -p build
	$(GO) build -trimpath -ldflags='-s -w -X phonedrive/internal/agent.Version=$(VERSION)' -o build/phonedrive ./cmd/phonedrive

app:
	$(PYTHON) scripts/build-app.py

dmg:
	$(PYTHON) scripts/build-app.py --dmg

install:
	$(PYTHON) scripts/install.py

test:
	$(GO) test -race ./internal/... ./cmd/...
	$(MAKE) test-app

test-app:
	mkdir -p build .cache/swift
	xcrun swiftc -swift-version 5 -module-cache-path .cache/swift -o build/app-core-tests app/Core.swift app/Tests/CoreTests.swift
	build/app-core-tests

check:
	$(GO) vet ./internal/... ./cmd/...
	$(PYTHON) -m py_compile scripts/*.py

audit:
	$(PYTHON) scripts/release-audit.py

source:
	$(PYTHON) scripts/release-audit.py --archive
