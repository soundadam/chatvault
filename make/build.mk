build:
	GOTOOLCHAIN=$(GOTOOLCHAIN) $(GO) build -o $(BINARY) ./cmd/chatvault

verify-mod:
	GOTOOLCHAIN=$(GOTOOLCHAIN) $(GO) mod verify

# Installs the freshly built binary into $(PREFIX)/bin (default ~/.local/bin,
# no sudo), then warns when another chatvault, such as a Homebrew one, comes
# earlier in PATH and would still be the one that runs.
PREFIX ?= $(HOME)/.local
install: build
	install -d "$(DESTDIR)$(PREFIX)/bin"
	install -m 0755 $(BINARY) "$(DESTDIR)$(PREFIX)/bin/chatvault"
	@echo "installed $(DESTDIR)$(PREFIX)/bin/chatvault"
	@found="$$(command -v chatvault || true)"; \
	if [ -z "$$found" ]; then \
		echo "note: $(PREFIX)/bin is not in PATH; add it, or run $(PREFIX)/bin/chatvault"; \
	elif [ "$$found" != "$(DESTDIR)$(PREFIX)/bin/chatvault" ]; then \
		echo "warning: chatvault in PATH is $$found, not this build;"; \
		echo "         put $(PREFIX)/bin first in PATH or remove the other copy (brew uninstall --cask chatvault)."; \
		echo "         which -a chatvault lists every copy"; \
	fi
