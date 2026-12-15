export GOWORK := off
export GOFLAGS := -mod=readonly
targets = parley-darwin-amd64 parley-darwin-arm64 parley-linux-amd64 parley-linux-arm64 parley-windows-amd64.exe parley-windows-arm64.exe
files = $(targets) LICENSE THIRD-PARTY.txt README.md DESIGN.md install.sh install.ps1

.PHONY: build test audit release

build:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o bin/parley .

test:
	go vet ./...
	go test -race ./...

audit:
	@test "$$(go env GOVERSION)" = "go$$(awk '/^go / {print $$2}' go.mod)"
	go mod tidy -diff
	go mod verify
	GOBIN="$(CURDIR)/bin" go install golang.org/x/vuln/cmd/govulncheck@v1.11.0
	@set -e; for os in darwin linux windows; do \
	  for arch in arm64 amd64; do \
	    echo "Checking $$os/$$arch"; \
	    GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 ./bin/govulncheck -test ./...; \
	  done; \
	done
	git diff --exit-code HEAD -- go.mod go.sum

release: audit
	@mkdir -p dist
	@set -e; for os in darwin linux windows; do \
	  for arch in arm64 amd64; do \
	    name=parley-$$os-$$arch; if [ "$$os" = windows ]; then name=$$name.exe; fi; \
	    echo "$$name"; \
	    GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/$$name .; \
	  done; \
	done
	@cp LICENSE DESIGN.md install.sh install.ps1 dist/
	# The standalone download has no repository artwork.
	@sed '1s|^# <picture>.*</picture>$$|# Parley|' README.md > dist/README.md
	@{ cat "$$(go env GOROOT)/LICENSE"; \
	  go list -m -f '{{.Path}} {{.Dir}}' all | while read -r mod dir; do \
	    if [ "$$mod" != parley ] && [ -n "$$dir" ]; then \
	      for f in "$$dir"/LICENSE*; do printf '\n\n%s\n\n' "$$mod"; cat "$$f"; done; \
	    fi; \
	  done; } > dist/THIRD-PARTY.txt
	@cd dist && shasum -a 256 $(files) > SHA256SUMS

.PHONY: site
site: test build release
	@set -e; version=$$(./bin/parley --version | cut -d' ' -f2); \
	grep -Fq "version=$$version" install.sh; grep -Fq "'$$version'" install.ps1; \
	out=bin/site/dl/$$version; mkdir -p bin/site/dl; mkdir "$$out"; \
	cp $(addprefix dist/,$(files)) "$$out/"; \
	cp install.sh install.ps1 site/public/* bin/site/; \
	(cd "$$out" && { echo "# parley $$version"; shasum -a 256 $(files); } > SHA256SUMS); \
	go run ./internal/sign "$$out"; \
	for f in "$$out"/*.sig; do openssl dgst -sha256 -verify release.pem -signature "$$f" "$${f%.sig}"; done
