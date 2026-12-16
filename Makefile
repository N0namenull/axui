# Single production build: VLESS over TCP with optional TLS or Reality. The
# with_utls tag keeps the UTLS fingerprint transport; ui embeds the panel.
TAGS ?= with_utls
UI_TAGS := $(TAGS),ui
LDFLAGS := -s -w -buildid=
ifneq ($(RELEASE_VERSION),)
LDFLAGS += -X github.com/n0namenull/axui/internal/api.releaseVersion=$(RELEASE_VERSION)
LDFLAGS += -X github.com/n0namenull/axui/internal/api.releaseRevision=$(RELEASE_REVISION)
endif

# Use the compiler pinned by go.mod, not whichever Go is on PATH.
GO ?= env GOTOOLCHAIN=go$(shell awk '$$1 == "go" {print $$2}' go.mod) go

# Prefer an installed nvm Node 22 toolchain; Vite needs Node 20.19+ or 22.12+.
NODE_BIN ?= $(shell ls -d $(HOME)/.nvm/versions/node/v22.*/bin 2>/dev/null | tail -1)
NPM := PATH="$(NODE_BIN):$$PATH" npm
# Preview identity is separate from the last published installer version.
DEMO_VERSION = $(shell cat version.txt)

.PHONY: test test-race coverage vet web build ui-demo build-router build-router-ci clean integration test-install check-language check-secrets test-secrets docs docs-preview memory memory-regression-unit memory-build-settings vulncheck sbom

check-language:
	python3 -B -m unittest discover -s test/language -v
	python3 tools/check-language.py

test-install:
	python3 -B -m unittest discover -s test/install -v
	python3 -B -m unittest discover -s test/entware -v

.PHONY: test-packages
test-packages:
	PYTHONPATH=tools/packages python3 -B -m unittest discover -s test/packages -v

test-secrets:
	python3 -B -m unittest discover -s test/secrets -v

# Scan commits reachable from HEAD. CI uses the same script for pull requests.
check-secrets:
	tools/scan-secrets.sh history

test: check-language test-install memory-regression-unit test-secrets
	$(GO) test -tags $(TAGS) ./internal/... ./cmd/...

# The race detector needs cgo and a C toolchain on Linux, whatever CGO_ENABLED says.
test-race:
	CGO_ENABLED=1 $(GO) test -race -tags $(TAGS) ./internal/... ./cmd/...

# Known vulnerabilities in reachable Go code, the pinned toolchain's standard
# library, and production frontend packages. Needs network access.
vulncheck:
	bash tools/vulncheck.sh .

# SPDX SBOM of the router binaries already built in dist/ and the embedded panel.
sbom:
	bash tools/generate-sbom.sh dist dist/axui.spdx.json "$(or $(RELEASE_VERSION),dev)"

coverage:
	$(GO) test -tags $(TAGS) -coverprofile=coverage.out ./internal/... ./cmd/...

vet:
	$(GO) vet -tags $(TAGS) ./...

# Share the actual production tags and compiler with the memory fixtures.
memory-build-settings:
	@printf '%s\n' '$(TAGS)'
	@$(GO) env GOVERSION

memory-regression-unit:
	python3 -B -m unittest discover -s test/memory -p 'test_*.py' -v

# Real 128 MiB gate: the production binary with the embedded UI.
memory: web
	sh test/memory/run.sh

# Embed the production web/dist-micro assets when building with the ui tag.
web:
	cd web && $(NPM) ci --no-audit --no-fund && $(NPM) run build:micro

build: memory
	$(GO) build -tags $(UI_TAGS) -o bin/axui ./cmd/axui

# Run the local preview without relabeling the normal development binary.
ui-demo: web
	$(GO) build -tags $(UI_TAGS) -ldflags "-X github.com/n0namenull/axui/internal/api.releaseVersion=v$(DEMO_VERSION)" -o bin/axui-demo ./cmd/axui
	mkdir -p bin/demo && ./bin/axui-demo -ui-demo -config examples/micro-demo.yaml

# Public targets keep the memory gate. CI-only names share the recipe and web
# prerequisite, but are not prerequisites of the public targets: parallel make
# must not compile before a failing gate finishes. CI-only names do not certify
# memory.
build-router: memory

# Cross-compile Linux router binaries; x86 uses baseline v1 and 32-bit SSE2.
build-router build-router-ci: web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-amd64 ./cmd/axui
	CGO_ENABLED=0 GOOS=linux GOARCH=386 GO386=sse2 $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-386 ./cmd/axui
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=5,softfloat $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-armv5 ./cmd/axui
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-arm64 ./cmd/axui
	CGO_ENABLED=0 GOOS=linux GOARCH=mipsle GOMIPS=softfloat $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-mipsle ./cmd/axui
	CGO_ENABLED=0 GOOS=linux GOARCH=mips GOMIPS=softfloat $(GO) build -tags $(UI_TAGS) -trimpath -ldflags "$(LDFLAGS)" -o dist/axui-micro-linux-mipsbe ./cmd/axui

clean:
	rm -rf bin dist web/dist-micro site

# Build the documentation site, as the Pages workflow does.
DOCS_VENV := .venv-docs
DOCS_PORT ?= 8097
$(DOCS_VENV)/bin/mkdocs: requirements-docs.txt
	python3 -m venv $(DOCS_VENV)
	$(DOCS_VENV)/bin/pip install -q -r requirements-docs.txt
	touch $@

docs: $(DOCS_VENV)/bin/mkdocs
	DOCS_SITE_URL=http://localhost:$(DOCS_PORT)/ $(DOCS_VENV)/bin/mkdocs build --strict

# Serve the built site at http://localhost:$(DOCS_PORT)/ (Russian at /ru/).
docs-preview: docs
	python3 -m http.server $(DOCS_PORT) --bind 127.0.0.1 --directory site

.PHONY: integration-netns-binary
integration-netns-binary:
	CGO_ENABLED=0 GOOS=linux $(GO) build -tags $(TAGS) -o dist/axui-test ./cmd/axui

# The required Network integration job exercises disposable network namespaces.
integration: integration-netns-binary
	CGO_ENABLED=0 GOOS=linux $(GO) build -tags $(TAGS) -o dist/sbserver-test ./test/netns/sbserver
	CGO_ENABLED=0 GOOS=linux $(GO) build -o dist/microprobe-test ./test/netns/microprobe
	CGO_ENABLED=0 GOOS=linux $(GO) test -c -tags $(TAGS),axui_netns -o dist/axui-daemon-test ./internal/daemon
	docker run --rm --privileged -v $(CURDIR)/dist/axui-test:/work/axui:ro \
		-v $(CURDIR)/dist/sbserver-test:/work/sbserver:ro \
		-v $(CURDIR)/dist/microprobe-test:/work/microprobe:ro \
		-v $(CURDIR)/dist/axui-daemon-test:/work/axui-daemon-test:ro \
		-v $(CURDIR)/test/netns:/work/test/netns:ro debian:bookworm-slim sh -c '\
		apt-get -qq update >/dev/null && apt-get -qq install -y --no-install-recommends \
		iptables iproute2 curl python3 >/dev/null 2>&1 && \
		ip netns add policy-route-test && ip -n policy-route-test link set lo up && \
		ip netns exec policy-route-test /work/axui-daemon-test -test.run "^TestEnrolledTProxyRollbackPreservesExistingPolicyRoute$$" -test.v && \
		ip netns del policy-route-test && ip netns add firewall-recovery-test && \
		ip netns exec firewall-recovery-test /work/axui-daemon-test -test.run "^TestFirewallRecoversWhenChainDisappearsBeforeInsert$$" -test.v && \
		ip netns del firewall-recovery-test && \
		sh /work/test/netns/run.sh'

.PHONY: integration-openwrt
integration-openwrt: web
	sh test/openwrt/run.sh "$(UI_TAGS)" $(GO)

.PHONY: integration-entware
integration-entware: web
	sh test/entware/run.sh "$(UI_TAGS)" $(GO)
