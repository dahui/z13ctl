# --match 'v*' restricts this to main-module tags. The api submodule is tagged
# api/vX.Y.Z in the same repository, and those tags land on more recent commits
# than the last release — without the filter, git describe picks one and the
# binary reports "api/v1.1.7" as its own version.
VERSION := $(shell git describe --tags --match 'v*' --always --dirty 2>/dev/null || echo "dev")
LDFLAGS  := -s -w -X github.com/voltaire-app/voltaire/v2/internal/version.Version=$(VERSION)

SYSTEMD_USER_DIR  := $(HOME)/.config/systemd/user
SYSTEMD_SYSTEM_DIR := /etc/systemd/system

# The pre-2.0 user units, disabled and removed by every install-service run.
# z13gui.service is in the list because voltaire-gui.service would otherwise
# race it: both are WantedBy=graphical-session.target, and with the
# compatibility symlinks installed ExecStart=z13gui resolves through
# /usr/local/bin to voltaire-gui itself — so the same drawer is started twice
# under two unit names, and the one a "systemctl --user restart voltaire-gui"
# refreshes is not necessarily the one that is running.
LEGACY_USER_UNITS := z13ctl.socket z13ctl.service z13gui.service

HIDBLOCKER_DIR := internal/gui/gamepad/hidblocker

# HERMETIC_PKGS is every package that compiles without CGO and GTK4 headers,
# derived rather than hand-listed so a newly added package is tested
# automatically. internal/gui (the cgo island) and voltaire-gui (the main
# package importing it) are excluded — that is the boundary: widgets there,
# decisions in the pure packages.
#
# internal/gui/gamepad and its hidblocker are then added back, because the
# criterion above is "compiles without CGO and GTK4 headers" and both do: they
# are an evdev reader and a cilium/ebpf loader that happen to live under
# internal/gui. The grep is a substring match, so it had been swallowing them by
# path rather than by rule — which is how a fix for a device-classification bug
# arrived from z13gui carrying 280 lines of tests that would never have run, and
# how hidblocker_test.go went unexecuted since it was written. Keep this list
# derived from the rule, not from where a file happens to sit.
#
# It is a recursive (=) variable so `sudo make install` never runs go list, and
# -e keeps a package that fails to load in the list, where go test then fails on
# it loudly. Without -e a broken package simply vanished, and with stderr
# discarded nothing said so. hermetic-check is the backstop: a run that finds
# fewer than HERMETIC_MIN packages is a load failure, not a smaller codebase.
HERMETIC_PKGS = $(shell go list -e ./... 2>/dev/null | \
	grep -v -e '/internal/gui' -e '/voltaire-gui'; \
	go list -e ./internal/gui/gamepad/... 2>/dev/null)
HERMETIC_MIN := 40

.PHONY: build build-gui build-all build-hwtest hermetic-check test race fmt-check cover lint mod-tidy snapshot changelog-check release-api release-prep install install-service uninstall-service install-perms-service uninstall-perms-service docs docs-api docs-build clean help

## build: compile voltaire with version from git tags
build:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o voltaire .

## build-gui: compile voltaire-gui (needs gtk4 + gtk4-layer-shell headers).
## The binary lands inside the source dir — a root dir and a root file cannot
## share the name voltaire-gui, and the directory keeps the plan's layout.
build-gui:
	CGO_ENABLED=1 go build -ldflags "$(LDFLAGS)" -o voltaire-gui/voltaire-gui ./voltaire-gui

## build-all: compile both binaries — the pair that ships as one package
# This is what "install" wants. "make build" alone leaves whatever voltaire-gui
# binary is already in the tree, and installing that beside a freshly built
# daemon is exactly the CLI/GUI version skew that shipping one package exists to
# make impossible.
build-all: build build-gui

## build-hwtest: compile voltaire-hwtest, a CLI/daemon that cannot reach the
## SMU mailbox — for hardware runs on power, fan or sleep handling, where a
## Curve Optimizer write is the one thing that has hard-locked the machine.
# The override points amd.smuDriverPath nowhere. -X silently does nothing for a
# symbol that does not exist, so a moved or renamed variable would build a
# binary that CAN write the mailbox while looking like the safe one. The check
# is that the symbol is in the binary: -X always sets an existing string var,
# so present means overridden. It is not a grep for the path — Go records the
# -ldflags text in the binary's build info, so the path is there even when -X
# hit nothing (found by the negative control). Unstripped for that reason.
HWTEST_SMU    := /nonexistent/ryzen_smu_drv
HWTEST_SYMBOL := github.com/voltaire-app/voltaire/v2/internal/drivers/amd.smuDriverPath
build-hwtest:
	CGO_ENABLED=0 go build -ldflags "-X github.com/voltaire-app/voltaire/v2/internal/version.Version=$(VERSION)-hwtest -X $(HWTEST_SYMBOL)=$(HWTEST_SMU)" -o voltaire-hwtest .
	@go tool nm voltaire-hwtest 2>/dev/null | grep -q ' $(HWTEST_SYMBOL)$$' || { rm -f voltaire-hwtest; \
		echo "build-hwtest: $(HWTEST_SYMBOL) is not in the binary, so the override did nothing — has it moved?" >&2; exit 1; }
	@echo "voltaire-hwtest: SMU mailbox pointed at $(HWTEST_SMU)"

## test: run all tests (both modules — api/ is separate, so ./... misses it).
## internal/gui is the cgo island and voltaire-gui is the main package that
## imports it; ./... would compile both, dragging GTK4 headers into what must
## stay a hermetic run. See HERMETIC_PKGS for the two subpackages that are in.
test: hermetic-check
	go test $(HERMETIC_PKGS)
	cd api && go test ./...

## race: run unit tests under the race detector (both modules)
race: hermetic-check
	go test -race $(HERMETIC_PKGS)
	cd api && go test -race ./...

## cover: run tests with coverage report (both modules)
cover: hermetic-check
	go test -coverprofile=coverage.out $(HERMETIC_PKGS)
	go tool cover -func=coverage.out
	cd api && go test -coverprofile=coverage.out ./... && go tool cover -func=coverage.out

# hermetic-check fails when the package list came back short (see HERMETIC_PKGS).
hermetic-check:
	@n=$$(echo $(HERMETIC_PKGS) | wc -w); \
	if [ "$$n" -lt $(HERMETIC_MIN) ]; then \
		echo "only $$n hermetic packages listed (expected at least $(HERMETIC_MIN)): go list failed? run: go list ./..."; \
		exit 1; \
	fi

## fmt-check: fail if any file needs gofmt (generated bpf2go bindings excluded)
fmt-check:
	@unformatted="$$(gofmt -l . | grep -v -e '^$(HIDBLOCKER_DIR)/blocker_' -e '^dist/' || true)"; \
	if [ -n "$$unformatted" ]; then \
		echo "These files need gofmt:"; \
		echo "$$unformatted"; \
		echo "Run: gofmt -w <file>"; \
		exit 1; \
	fi

## lint: check formatting, then run golangci-lint (both modules)
lint: fmt-check
	golangci-lint run ./...
	cd api && golangci-lint run ./...

## mod-tidy: tidy go.mod for all modules in the repo
mod-tidy:
	go mod tidy
	cd api && go mod tidy

## snapshot: build a local snapshot release via goreleaser (no publish) and check its artifacts
snapshot:
	goreleaser release --snapshot --clean
	scripts/check-dist.sh

## changelog-check: check CHANGELOG.md's format (make test checks it too)
changelog-check:
	go run ./internal/tools/changelog check

## release-api: tag the api module, API=X.Y.Z (docs/releasing.md; pushing is yours)
release-api:
	@test -n "$(API)" || { echo "usage: make release-api API=X.Y.Z"; exit 2; }
	scripts/release.sh api $(API)

## release-prep: release CHANGELOG.md's Unreleased section and tag vX.Y.Z, RELEASE=X.Y.Z (docs/releasing.md)
release-prep:
	@test -n "$(RELEASE)" || { echo "usage: make release-prep RELEASE=X.Y.Z"; exit 2; }
	scripts/release.sh prep $(RELEASE)

## install: install voltaire (and voltaire-gui if built) to /usr/local/bin (requires sudo, build-all first)
install:
	install -Dm755 voltaire /usr/local/bin/voltaire
# Compatibility symlinks for the pre-2.0 command names, matching what the
# distribution packages ship. Replace a stale 1.x *binary* at these paths as
# well: /usr/local/bin precedes /usr/bin, so a leftover from a pre-rename
# "make install" would shadow the packaged symlink and keep answering scripts
# with 1.x behaviour forever. That precedence also means these symlinks decide
# what a *unit* named ExecStart=z13gui runs — see LEGACY_USER_UNITS.
	ln -sfn voltaire /usr/local/bin/z13ctl
# The GUI is optional here — a headless install legitimately wants the CLI
# alone — but optional must not mean silently stale, and both halves of the old
# "[ -f x ] && install ... || true" were wrong for that: it reported nothing
# when the binary was absent, and the trailing "|| true" swallowed a genuine
# install failure with it. The version is read out of the binary rather than by
# running it, because this recipe runs as root and voltaire-gui's first
# statement is theme.MigrateFromZ13gui(); grep needs -a since these are ELF.
#
# setcap runs on every install because install(1) replaces the file, and file
# capabilities do not survive that: a source install that ran setcap once lost
# the gamepad blocker (CAP_BPF + CAP_PERFMON) on its next "make install", and
# fell back to pausing Steam with nothing saying why. The packages' install
# scripts already do the same. Best-effort with a note, not a failure: a
# filesystem without xattrs, or no setcap binary, still gets a working drawer.
	@if [ ! -f voltaire-gui/voltaire-gui ]; then \
		echo "NOTE: voltaire-gui is not built — installing the CLI only."; \
		echo "      Run 'make build-all' to include the drawer."; \
	else \
		install -Dm755 voltaire-gui/voltaire-gui /usr/local/bin/voltaire-gui; \
		ln -sfn voltaire-gui /usr/local/bin/z13gui; \
		setcap cap_bpf,cap_perfmon+ep /usr/local/bin/voltaire-gui 2>/dev/null || \
			echo "NOTE: could not set CAP_BPF/CAP_PERFMON on voltaire-gui; the gamepad blocker will fall back to pausing Steam."; \
		if [ "$(VERSION)" != "dev" ] && ! grep -aqF "$(VERSION)" voltaire-gui/voltaire-gui; then \
			echo "WARNING: voltaire-gui was built from a different tree than voltaire ($(VERSION))."; \
			echo "         Run 'make build-all' and install again — a skewed pair is not a"; \
			echo "         configuration this project tests."; \
		fi; \
	fi

## install-service: install and enable the voltaire systemd user units, daemon and GUI (disables the pre-2.0 z13ctl/z13gui units)
install-service:
	-systemctl --user disable --now $(LEGACY_USER_UNITS) 2>/dev/null
	rm -f $(addprefix $(SYSTEMD_USER_DIR)/,$(LEGACY_USER_UNITS))
	install -Dm644 contrib/systemd/user/voltaire.socket $(SYSTEMD_USER_DIR)/voltaire.socket
	install -Dm644 contrib/systemd/user/voltaire.service $(SYSTEMD_USER_DIR)/voltaire.service
# voltaire-gui.service is packaged in contrib/ and enabled by every distribution
# package, but no make target installed it — so a source install had no drawer
# unit at all and "systemctl --user restart voltaire-gui" failed with "unit not
# found" while the pre-2.0 z13gui.service quietly kept the drawer running.
	install -Dm644 contrib/systemd/user/voltaire-gui.service $(SYSTEMD_USER_DIR)/voltaire-gui.service
	systemctl --user daemon-reload
	systemctl --user enable --now voltaire.socket voltaire.service
	systemctl --user enable voltaire-gui.service
# "systemctl --user disable" removes symlinks under ~/.config/systemd/user and
# nothing else. The pre-2.0 packages enable their units with --global, which
# writes /etc/systemd/user/*.target.wants — root-owned, outside this target's
# reach, and reinstated at every login. The disable above therefore *looks*
# like it worked (the unit does stop) while is-enabled still reports enabled.
#
# Masking is the one way a target running as the user can hold that shut, and
# it has to hold: with both units enabled, login runs the same binary twice
# (ExecStart=z13gui resolves through the compatibility symlink) and the loser
# of the GApplication race forwards "activate" to the winner, which the drawer
# reads as a toggle and opens itself in the user's face. The Conflicts= in our
# units keeps that to one process but does not decide which unit survives;
# this does. Reversed by uninstall-service, and by "systemctl --user unmask".
	@masked=""; \
	for u in $(LEGACY_USER_UNITS); do \
		if [ "$$(systemctl --user is-enabled $$u 2>/dev/null)" = "enabled" ]; then \
			systemctl --user mask $$u >/dev/null 2>&1 && masked="$$masked $$u"; \
		fi; \
	done; \
	if [ -n "$$masked" ]; then \
		systemctl --user daemon-reload; \
		echo "NOTE: masked pre-2.0 unit(s) still enabled system-wide by an old package:$$masked"; \
		echo "      A --user disable cannot remove a --global enable, so they would have"; \
		echo "      returned at next login and raced the voltaire units."; \
		echo "      Undo with 'systemctl --user unmask', or remove the old package for good."; \
	fi
# Start the drawer only where it can run: voltaire-gui.service is
# PartOf=graphical-session.target, so starting it from a TTY only fails.
	@if systemctl --user --quiet is-active graphical-session.target 2>/dev/null; then \
		systemctl --user restart voltaire-gui.service && echo "voltaire-gui restarted."; \
	else \
		echo "No graphical session — voltaire-gui.service starts at next login."; \
	fi
	@echo "Units installed. Verify with 'systemctl --user status voltaire.service voltaire-gui.service'."

## uninstall-service: stop and remove the voltaire systemd user units
uninstall-service:
	-systemctl --user disable --now voltaire.socket voltaire.service voltaire-gui.service
	rm -f $(SYSTEMD_USER_DIR)/voltaire.socket $(SYSTEMD_USER_DIR)/voltaire.service \
	      $(SYSTEMD_USER_DIR)/voltaire-gui.service
# Leave nothing of ours behind, including the masks install-service applied:
# uninstalling voltaire is precisely when a still-installed pre-2.0 package
# should be allowed to work again.
	-systemctl --user unmask $(LEGACY_USER_UNITS) 2>/dev/null
	systemctl --user daemon-reload
	@echo "Units removed."

## install-perms-service: run voltaire setup for this machine: udev rules + boot unit (requires sudo)
# setup writes the unit (and the udev rules) for this machine, cleans up the
# pre-2.0 z13ctl-perms.service, and enables it. Run after `sudo make install`.
install-perms-service:
	@test -x /usr/local/bin/voltaire || { echo "run 'sudo make install' first"; exit 1; }
	/usr/local/bin/voltaire setup
	@echo "Permissions installed. Run 'systemctl status voltaire-perms' to verify."

## uninstall-perms-service: undo voltaire setup (requires sudo)
uninstall-perms-service:
	/usr/local/bin/voltaire setup --remove

API_GO_PAGE := website/docs/dev/api-go.md
# gomarkdoc links each symbol to its source line, and left to itself it takes
# the repository from the git remote and its default branch — on this tree
# github.com/dahui/z13ctl's main, a different api with different line
# numbers. The canonical repository is named here instead, and the tool is
# pinned so a regeneration changes only what the api changed.
GOMARKDOC       := github.com/princjef/gomarkdoc/cmd/gomarkdoc@v1.1.0
API_REPO_URL    ?= https://github.com/voltaire-app/voltaire
API_REPO_BRANCH ?= main

## docs-api: regenerate the Go API reference page from api/ doc comments (commit the result)
docs-api:
	printf -- '---\ntitle: Go API Reference\ndescription: Generated reference for every exported type and function in the voltaire api module.\n---\n\n' > $(API_GO_PAGE)
	go run $(GOMARKDOC) --repository.url $(API_REPO_URL) --repository.default-branch $(API_REPO_BRANCH) \
		./api/... | sed -e 's/^# api$$/# Go API Reference/' -e 's/^# plugin$$/# Plugin SDK (api\/plugin)/' >> $(API_GO_PAGE)

## docs: serve the website locally (run docs-api first if api/ changed)
docs:
	cd website && pnpm install && pnpm dev

## docs-build: build the website as CI does
docs-build:
	cd website && pnpm install && pnpm build

## clean: remove all generated build and test artifacts
clean:
	rm -f voltaire voltaire-hwtest z13ctl voltaire-gui/voltaire-gui
	rm -rf dist/
	find . -name '*.test' -delete
	find . -name 'coverage.out' -o -name 'coverage.*' -o -name '*.coverprofile' -o -name 'profile.cov' | xargs rm -f

## help: list available targets
help:
	@grep -E '^##' Makefile | sed 's/^## /  /'
