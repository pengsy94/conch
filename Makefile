VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
BUILD_DATE ?= $(shell date +%Y-%m-%dT%H:%M:%S)
LDFLAGS := -s -w -X conch/internal/cli.Version=$(VERSION) -X conch/internal/cli.BuildDate=$(BUILD_DATE)
DIST_DIR := dist
TARGETS := darwin/arm64 darwin/amd64 windows/amd64

.PHONY: build test vet check dist clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o conch ./cmd/conch

test:
	go test ./...

vet:
	go vet ./...

check: vet test

dist:
	@mkdir -p $(DIST_DIR)
	@for target in $(TARGETS); do \
		os=$${target%/*}; \
		arch=$${target#*/}; \
		ext=""; \
		if [ "$$os" = "windows" ]; then ext=".exe"; fi; \
		name="conch_$(VERSION)_$${os}_$${arch}"; \
		dir="$(DIST_DIR)/$$name"; \
		mkdir -p "$$dir" || exit 1; \
		echo "==> building $$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o "$$dir/conch$$ext" ./cmd/conch || exit 1; \
		cp README.md LICENSE "$$dir/" || exit 1; \
		if [ "$$os" = "windows" ]; then \
			(cd $(DIST_DIR) && zip -qr "$$name.zip" "$$name") || exit 1; \
		else \
			tar -czf "$(DIST_DIR)/$$name.tar.gz" -C $(DIST_DIR) "$$name" || exit 1; \
		fi; \
	done
	@cd $(DIST_DIR) && \
		if command -v sha256sum >/dev/null 2>&1; then \
			sha256sum conch_$(VERSION)_*.tar.gz conch_$(VERSION)_*.zip > SHA256SUMS; \
		else \
			shasum -a 256 conch_$(VERSION)_*.tar.gz conch_$(VERSION)_*.zip > SHA256SUMS; \
		fi
	@ls -lh $(DIST_DIR)/conch_$(VERSION)_* $(DIST_DIR)/SHA256SUMS

clean:
	rm -rf $(DIST_DIR)
