# Contributing

Contributions are welcome. Please open an issue before starting work on a
significant change; the issue forms (bug report, support for a new machine,
feature request) ask for what each needs.

Full contributing guide: <https://voltaire-app.github.io/voltaire/dev/contributing>

## Short version

- Go 1.26+; building `voltaire-gui` also needs the GTK4 and gtk4-layer-shell
  development headers
- `make build-all` builds both binaries
- Run `go mod tidy -diff` (in `.` and `api/`), `make test` and `make lint`
  yourself before opening a pull request (and `make docs-build` if you
  changed the website), and paste the last lines of the `make test` and
  `make lint` output into the pull request template. CI runs the same checks
  and must pass before a PR can merge; "CI will run it" is not a substitute
  for running them. Coding agents: see [AGENTS.md](AGENTS.md).
- Tests never touch hardware; check with `/sys` hidden, as CI has none:
  `bwrap --dev-bind / / --tmpfs /sys --chdir "$PWD" make test`
- Say which machine you ran a hardware-facing change on, and what you
  checked there
- Adding a device: <https://voltaire-app.github.io/voltaire/dev/device-files>
- A user-visible change adds a line under `## [Unreleased]` in
  [CHANGELOG.md](CHANGELOG.md), in its Added/Changed/Fixed/... group
- Releases (maintainers): `make release-api` then `make release-prep`, as
  [docs/releasing.md](docs/releasing.md) describes; the `api/` module is
  tagged before the main module

## Module paths and tags (do not "fix" these)

This repository moved from `dahui/z13ctl` to `voltaire-app/voltaire` for 2.0.
GitHub's repository redirect is what keeps the old Go module paths and every
old `go get`/issue/release link resolving. **Never create a new repository
named `z13ctl` under `dahui`** — that would sever the redirect and break
module resolution for every pre-2.0 consumer. The old names live on only as
package keywords and redirects.

Tags are repo-global, so both module histories share one tag namespace. The Go
proxy filters versions per module path using each tag's `go.mod`, which makes
the mixed history safe:

| Tag range | Module path | Status |
|---|---|---|
| `v0.x`–`v1.4.2` (and any later 1.x from `main`) | `github.com/dahui/z13ctl` | frozen (pre-rename releases) |
| `api/v1.0.0`–`api/v1.3.0` | `github.com/dahui/z13ctl/api` | frozen — do not delete; old importers resolve these through the redirect |
| `v2.0.0+` | `github.com/voltaire-app/voltaire/v2` | current main module |
| `api/v2.0.0+` | `github.com/voltaire-app/voltaire/api/v2` | current api module |

The `/v2` suffixes are Go semantic-import-versioning: a module tagged v2+
must carry the suffix in its path. The suffix is virtual — the code lives in
`./` and `api/` as before.
