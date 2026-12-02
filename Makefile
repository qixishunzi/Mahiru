# Mahiru build targets. Requires Go (see go.mod) and Node.js only for the web UI.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w -X mahiru/internal/version.Version=$(VERSION) -X mahiru/internal/version.Commit=$(COMMIT) -X mahiru/internal/version.BuildDate=$(DATE)
DIST    := dist
# The agent lives in github.com/qixishunzi/Mahiru-Agent; `make agent` builds the
# version the panel is pinned to in go.mod (for local bundles and Docker).
AGENT_MOD     := github.com/qixishunzi/Mahiru-Agent
AGENT_VERSION ?= $(shell go list -m -f '{{.Version}}' $(AGENT_MOD))

.PHONY: all web build panel agent test vet lint fmt docker clean checksums sbom

all: web build

web:
	cd web && npm ci && npm run build

build: panel checksums

# the UI is compiled into the panel binary (web/embed.go): build it first when it is missing
panel: $(if $(wildcard web/dist/index.html),,web)
	@mkdir -p $(DIST)
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o $(DIST)/mahiru-panel-linux-$$arch ./cmd/mahiru-panel || exit 1; \
	done

# dist/agent/: agent binaries + SHA256SUMS + VERSION, the layout scripts/mahiru.sh
# reads from MAHIRU_FROM/agent (releases come from the Mahiru-Agent repository)
agent:
	@mkdir -p $(DIST)/agent
	for arch in amd64 arm64; do \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -ldflags "-s -w -X $(AGENT_MOD)/version.Version=$(AGENT_VERSION)" -o $(DIST)/agent/mahiru-agent-linux-$$arch $(AGENT_MOD)/cmd/mahiru-agent || exit 1; \
	done
	cd $(DIST)/agent && sha256sum mahiru-agent-* > SHA256SUMS && echo $(AGENT_VERSION) > VERSION

checksums:
	cd $(DIST) && sha256sum mahiru-panel-* > SHA256SUMS

test:
	go test ./...

race:
	CGO_ENABLED=1 go test -race ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w ./cmd ./internal ./pkg

lint: vet
	@test -z "$$(gofmt -l ./cmd ./internal ./pkg)" || (echo "gofmt needed"; gofmt -l ./cmd ./internal ./pkg; exit 1)
	cd web && npm run lint && npm run typecheck

docker:
	docker build -f deploy/docker/Dockerfile -t mahiru/panel:$(VERSION) .

sbom:
	go version -m $(DIST)/mahiru-panel-linux-amd64 > $(DIST)/sbom-panel.txt

clean:
	rm -rf $(DIST)
