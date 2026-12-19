# Instructions for coding agents

If you are an AI coding agent (Claude Code, Codex, Copilot, Cursor or any
other) preparing a change or a pull request for this repository, these rules
apply to you.

## Before you open a pull request

Run these from the repository root, and make sure every one passes:

```sh
go mod tidy -diff && (cd api && go mod tidy -diff)
make test          # both modules, no hardware, no cgo
make lint          # gofmt check + golangci-lint v2.15.0 over the full tree
make build-all     # both binaries
make docs-build    # only if you changed anything under website/
```

`make lint` and `make build-all` compile the GTK GUI, so they need the GTK4
and gtk4-layer-shell development headers. Install them; do not skip the step.
CI formats and tests with the Go version in `go.mod` (1.26); a newer
toolchain's `gofmt` can align comments differently, so a file clean locally
can fail CI's `make fmt-check`.

- **"CI will run it" is not acceptable.** Run the checks yourself, before you
  open the PR. CI is a backstop, not a substitute.
- **Paste the output** of `make test` and `make lint` into the PR template's
  **How it was tested** section (the last few lines of each are enough), and
  name the machine you ran a hardware-facing change on. A PR without
  that output, or whose CI checks fail, is not reviewed.
- If a check fails and you cannot fix it, say so in the PR and explain why,
  rather than opening the PR as if it passed.
- If you could not run a check at all (missing toolchain or headers), do not
  open the PR. Tell the person you are working for what is missing.

## While you work

- Tests must not need hardware and must never write to real sysfs. Follow
  the fakes in each package's tests (`newFakeSysfs`, `fakeDaemon`). Run the
  suite once with `/sys` hidden, as CI has none:
  `bwrap --dev-bind / / --tmpfs /sys --chdir "$PWD" make test`.
- New behavior needs a test. A new guard needs a negative control: break what
  it guards and confirm the test fails.
- A user-visible change adds a line under `## [Unreleased]` in
  `CHANGELOG.md`, in its Added/Changed/Fixed/... group (`make test` checks
  the file's format).
- A new device-file key must be documented in
  `website/docs/dev/device-files.md`, and a new driver method needs an entry
  in `website/docs/dev/drivers.md`.
- Do not run `git stash`, and do not rewrite history on a shared branch.
- Read `CONTRIBUTING.md` and `CLAUDE.md` for the project's conventions.
