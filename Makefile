# Builds and installs rexide from source.
#
#	make                        build ./rexide, which runs from this checkout
#	make install                install to ~/.local
#	make install PREFIX=/opt/x  install somewhere else
#	make test                   run the Go tests that don't need Rex
#	make test-editors           run the Lua and editor plugin tests: needs nvim and vim
#	make dist                   build the release tarballs in ./dist
#
# The Nix package installs share/rexide with install-share, so the list of files
# is only here.

PREFIX ?= $(HOME)/.local
share = $(DESTDIR)$(PREFIX)/share/rexide

.PHONY: build install install-share uninstall test test-editors dist

build:
	go build -trimpath -ldflags "-s -w" -o rexide ./cmd/rexide

install: build install-share
	mkdir -p "$(DESTDIR)$(PREFIX)/bin"
	install -m 755 rexide "$(DESTDIR)$(PREFIX)/bin/rexide"

# The Lua for Rex's config, the editor plugins, the agent skill and the licences.
# Old copies go first, so that files removed from rexide don't stay behind.
install-share:
	mkdir -p "$(share)"
	cd "$(share)" && rm -rf lua nvim vim skills licenses
	cp -R lua nvim vim skills licenses "$(share)/"
	install -m 644 LICENSE "$(share)/licenses/rexide.txt"

uninstall:
	rm -f "$(DESTDIR)$(PREFIX)/bin/rexide"
	rm -rf "$(share)"

test:
	go vet ./...
	go test ./...

test-editors: build
	nvim --headless -l test/lua/run.lua
	REXIDE_BIN=./rexide nvim --headless -u NONE -l test/nvim/adapter_spec.lua
	REXIDE_BIN=./rexide vim -Nu NONE -i NONE -es -S test/vim/adapter_test.vim

# Each tarball has the layout of make install. install.sh downloads them.
dist:
	rm -rf dist
	mkdir -p dist
	set -e; stage=$$(mktemp -d); trap 'rm -rf "$$stage"' EXIT; \
	for target in x86_64-linux aarch64-linux x86_64-macos aarch64-macos; do \
		name=rexide-$$target; \
		case $$target in x86_64-*) arch=amd64 ;; *) arch=arm64 ;; esac; \
		case $$target in *-macos) os=darwin ;; *) os=linux ;; esac; \
		mkdir -p "$$stage/$$name/bin"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "-s -w" \
			-o "$$stage/$$name/bin/rexide" ./cmd/rexide; \
		$(MAKE) install-share DESTDIR= PREFIX="$$stage/$$name"; \
		cp LICENSE README.md "$$stage/$$name/"; \
		tar -C "$$stage" -czf "dist/$$name.tar.gz" "$$name"; \
	done
	cd dist && shasum -a 256 rexide-*.tar.gz > checksums.txt
