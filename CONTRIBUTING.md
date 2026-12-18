# Contributing

Contributions are welcome. Please open an issue before starting work on a
significant change.

Full contributing guide: <https://dahui.github.io/z13ctl/contributing/>

## Short version

- Run `make test && make lint` yourself before opening a pull request, and paste
  the output into the PR description. CI runs the same checks and must pass
  before a PR can merge; "CI will run it" is not a substitute for running
  them. Coding agents: see [AGENTS.md](AGENTS.md).
- Tests do not require hardware
- The `api/` module must be tagged before the main module on releases
