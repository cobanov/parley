.PHONY: build test release

build:
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o bin/room .

test:
	go vet ./...
	go test -race ./...

release:
	@mkdir -p dist
	@set -e; for os in darwin linux windows; do \
	  for arch in arm64 amd64; do \
	    name=room-$$os-$$arch; if [ "$$os" = windows ]; then name=$$name.exe; fi; \
	    echo "$$name"; \
	    GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o dist/$$name .; \
	  done; \
	done
	@cp LICENSE README.md DESIGN.md dist/
	@{ cat "$$(go env GOROOT)/LICENSE"; \
	  go list -m -f '{{.Path}} {{.Dir}}' all | while read -r mod dir; do \
	    if [ "$$mod" != room ] && [ -n "$$dir" ]; then \
	      for f in "$$dir"/LICENSE*; do printf '\n\n%s\n\n' "$$mod"; cat "$$f"; done; \
	    fi; \
	  done; } > dist/THIRD-PARTY.txt
	@cd dist && shasum -a 256 room-* LICENSE *.md THIRD-PARTY.txt > SHA256SUMS

.PHONY: site
site: build release
	@set -e; version=$$(./bin/room --version | cut -d' ' -f2); \
	grep -Fq "version=$$version" install.sh; grep -Fq "'$$version'" install.ps1; \
	out=bin/site/dl/$$version; mkdir -p "$$out"; \
	cp dist/room-* dist/LICENSE dist/THIRD-PARTY.txt "$$out/"; \
	cp install.sh install.ps1 bin/site/; \
	(cd "$$out" && { echo "# room $$version"; shasum -a 256 room-*-amd64 room-*-arm64 room-*.exe LICENSE THIRD-PARTY.txt; } > SHA256SUMS); \
	go run ./internal/sign "$$out"; \
	for f in "$$out"/*.sig; do openssl dgst -sha256 -verify release.pem -signature "$$f" "$${f%.sig}"; done
