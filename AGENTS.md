# Instructions for coding agents

If you are an AI coding agent (Claude Code, Codex, Copilot, Cursor or any
other) preparing a change or a pull request for this repository, these rules
apply to you.

## Before you open a pull request

Run these from the repository root, and make sure every one passes:

```sh
go mod tidy -diff && (cd api && go mod tidy -diff)
make test
make lint          # golangci-lint v2.15.0, both modules
gofmt -l .         # must print nothing
```

- **"CI will run it" is not acceptable.** Run the checks yourself, before you
  open the PR. CI is a backstop, not a substitute.
- **Paste the output** of `make test` and `make lint` into the PR description
  under **Testing** (the last few lines of each are enough). A PR without
  that output, or whose CI checks fail, is not reviewed.
- If a check fails and you cannot fix it, say so in the PR and explain why,
  rather than opening the PR as if it passed.
- If you could not run a check at all (no Go toolchain, no golangci-lint),
  do not open the PR. Tell the person you are working for what is missing.

## While you work

- Tests must not need hardware and must never write to real sysfs. Follow
  the existing fakes in each package's tests.
- New behavior needs a test. A new guard needs a negative control: break what
  it guards and confirm the test fails.
- Keep `go.mod`/`go.sum` tidy in both modules (`make mod-tidy`).
- Do not run `git stash`, and do not rewrite history on a shared branch.
- Read `CONTRIBUTING.md` and `CLAUDE.md` for the project's conventions.
