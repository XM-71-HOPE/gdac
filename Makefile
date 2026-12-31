PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin

.PHONY: build install test release

build:
	CGO_ENABLED=0 go build -trimpath -o bin/ ./cmd/...

install: build
	install -d "$(DESTDIR)$(BINDIR)"
	install -m 0755 bin/gdac bin/gdacd "$(DESTDIR)$(BINDIR)/"

test:
	go test ./...

release:
	bash scripts/release.sh
