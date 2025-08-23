# ---- config ----
BIN        := gallery
CMD        := ./cmd/gallery
CONFIG     ?= example.config.yaml
GO         ?= go
GOFLAGS    ?= -trimpath -buildvcs=true
LDFLAGS    ?=
TAGS       ?=

# Cross Build (anpassbar)
TARGETS    ?= linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

# ---- helpers ----
define build_target
	@echo ">> build $(1)"
	@GOOS=$(word 1,$(subst /, ,$(1))) GOARCH=$(word 2,$(subst /, ,$(1))) \
		$(GO) build $(GOFLAGS) -tags '$(TAGS)' -ldflags '$(LDFLAGS)' -o dist/$(BIN)-$(subst /,-,$(1)) $(CMD)
endef

# ---- default ----
.PHONY: all
all: deps fmt vet build

.PHONY: deps
deps:
	$(GO) mod tidy
	$(GO) mod download all

# ---- quality ----
.PHONY: fmt
fmt:
	$(GO) fmt ./...

.PHONY: vet
vet:
	$(GO) vet ./...

.PHONY: tidy
tidy:
	$(GO) mod tidy

.PHONY: test
test:
	$(GO) test ./...

# ---- build/run ----
.PHONY: build
build:
	@mkdir -p bin
	$(GO) build $(GOFLAGS) -tags '$(TAGS)' -ldflags '$(LDFLAGS)' -o bin/$(BIN) $(CMD)

.PHONY: run
run: build
	./bin/$(BIN) -config $(CONFIG)

.PHONY: clean
clean:
	@rm -rf bin dist

# ---- release ----
.PHONY: release
release:
	@mkdir -p dist
	$(foreach t,$(TARGETS),$(call build_target,$(t)))
	@cd dist && sha256sum * > SHA256SUMS || shasum -a 256 * > SHA256SUMS

# ---- docker (optional) ----
.PHONY: docker-build
docker-build:
	docker build -t $(BIN):local .

.PHONY: docker-run
docker-run:
	docker run --rm -p 8080:8080 -v $$(pwd)/:/app -w /app $(BIN):local ./bin/$(BIN) -config $(CONFIG)

# ---- help ----
.PHONY: help
help:
	@echo "Targets:"
	@echo "  make build           # baut ./bin/$(BIN)"
	@echo "  make run             # startet mit -config $(CONFIG)"
	@echo "  make test            # Unit-Tests"
	@echo "  make release         # Cross-Build in ./dist"
	@echo "  make fmt vet tidy    # Pflege"
	@echo "  make clean           # räumt auf"
