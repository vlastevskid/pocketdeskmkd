GO  ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
BIN := $(HOME)/.local/bin/pocketdeskmkd
APP := $(HOME)/.local/share/applications/pocketdeskmkd.desktop

build:
	$(GO) build -o pocketdeskmkd .

test:
	$(GO) vet .
	$(GO) test .

install:
	$(GO) build -o $(BIN) .
	sed 's| pocketdeskmkd$$| $(BIN)|' pocketdeskmkd.desktop > pocketdeskmkd.desktop.tmp
	install -Dm644 pocketdeskmkd.desktop.tmp $(APP)
	rm -f pocketdeskmkd.desktop.tmp

.PHONY: build test install
