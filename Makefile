GO   ?= $(shell command -v go 2>/dev/null || echo $(HOME)/.local/go/bin/go)
BIN  := $(HOME)/.local/bin/pocketdeskmkd
APP  := $(HOME)/.local/share/applications/pocketdeskmkd.desktop
ICON := $(HOME)/.local/share/icons/hicolor/256x256/apps/pocketdeskmkd.png
DESK := $(shell xdg-user-dir DESKTOP 2>/dev/null || echo $(HOME)/Desktop)/pocketdeskmkd.desktop

build:
	$(GO) build -o pocketdeskmkd .

test:
	$(GO) vet .
	$(GO) test .

install:
	mkdir -p $(dir $(BIN))
	$(GO) build -o $(BIN).new . && mv -f $(BIN).new $(BIN)
	install -Dm644 pocketdeskmkd.png $(ICON)
	sed -e 's| pocketdeskmkd$$| $(BIN)|' -e 's|^Icon=.*|Icon=$(ICON)|' pocketdeskmkd.desktop > pocketdeskmkd.desktop.tmp
	install -Dm644 pocketdeskmkd.desktop.tmp $(APP)
	install -Dm755 pocketdeskmkd.desktop.tmp "$(DESK)"
	-gio set "$(DESK)" metadata::trusted true 2>/dev/null
	rm -f pocketdeskmkd.desktop.tmp

.PHONY: build test install
