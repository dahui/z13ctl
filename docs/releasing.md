# Releasing

How a voltaire release is cut. The scripts check, commit and tag; every push
is a step you run yourself, and pushing a `v*` tag is what publishes.

## What runs where

- **`CHANGELOG.md`** is the source of every release's notes. User-visible
  changes go under `## [Unreleased]` as they land (Keep a Changelog 1.1.0:
  Added, Changed, Deprecated, Removed, Fixed, Security). `make test` checks
  its format through `internal/tools/changelog`.
- **`scripts/release.sh`** (`make release-api`, `make release-prep`) does the
  local half: preflight checks, the api tag, the changelog's release section,
  the build against the published api module, the release commit and tag.
- **`.github/workflows/release.yml`** runs on the tag: it takes the release
  notes from the changelog (a tag with no section fails before anything is
  built), runs goreleaser in the Arch container (the GUI needs GTK4 headers),
  checks the artifacts with `scripts/check-dist.sh`, then publishes the AUR
  package.
- **CI** builds a goreleaser snapshot on every pull request and runs the same
  artifact check, so a packaging mistake fails there rather than at release.
  goreleaser is pinned (v2.20.3) in both workflows; bump them together.

## Cutting a release

1. Make sure `## [Unreleased]` in `CHANGELOG.md` says everything the release
   changes. Edit it in an ordinary pull request.
2. On an up-to-date `main` whose CI has passed:
   - **If `api/` changed since its last `api/v*` tag**, tag it first. The main
     module's `go.mod` must already require the version you are tagging
     (`go mod edit -require=github.com/voltaire-app/voltaire/api/v2@vX.Y.Z`,
     merged like any change):

     ```sh
     make release-api API=X.Y.Z
     git push origin api/vX.Y.Z
     ```

   - Then the release itself:

     ```sh
     make release-prep RELEASE=X.Y.Z
     git show --stat HEAD && git show vX.Y.Z     # review
     git push --atomic origin main vX.Y.Z
     ```

   `release-prep` refuses while `api/` has untagged changes or its tag is not
   on origin. It drops the `replace` that points the main module at `./api`,
   fetches the api module from the repository itself (`GOPROXY=direct`, as a
   plugin author's build will), builds, turns `[Unreleased]` into
   `[X.Y.Z] - <today, UTC>` with its compare link, commits
   `chore(release): vX.Y.Z` and tags it with the release notes. Anything that
   fails before the commit puts `go.mod`, `go.sum` and `CHANGELOG.md` back.
3. Watch the Release workflow. The GitHub release body is the changelog
   section; the AUR job follows it for any tag without a `-` (pre-releases
   skip the AUR).

## Pre-releases (release candidates, betas)

A version with a suffix (`X.Y.Z-rc.1`, `X.Y.Z-beta.2`, `X.Y.Z-alpha.1`) is a
pre-release:

```sh
make release-prep RELEASE=2.0.0-rc.1
git show v2.0.0-rc.1                          # review
git push origin v2.0.0-rc.1
```

- It is only a tag on the current commit: no commit, and `CHANGELOG.md`,
  the api module and the `./api` replace stay as they are. It builds against
  `./api`, so it needs no api tag.
- Its release notes are the `## [Unreleased]` section as it stands, under a
  "Pre-release of X.Y.Z" line, with a diff from the last release. The final
  release still releases the whole section, so nothing is written twice.
- GitHub marks it a pre-release (goreleaser's `prerelease: auto`), and the
  AUR job skips any tag with a `-`.
- Its packages sort before the final release, so installing the final
  upgrades them: deb and rpm `2.0.0~rc.1`, Arch `0:2.0.0rc.1-1` (the epoch is
  what makes nfpm keep the suffix; see `.goreleaser.yml`).
  `scripts/check-dist.sh` checks all three versions.
- The script refuses a pre-release of a version that is already released.

Pre-releases order as pacman, dpkg and rpm all agree: `alpha` < `beta` <
`rc`, and `rc.2` after `rc.1`. Stick to those words and a dot before the
number.

## Where the release commit goes

The push goes straight to `main`, which the ruleset allows only through the
admin bypass. If you would rather review it as a pull request, run
`release-prep` on a branch with `RELEASE_BRANCH=<branch>`, merge that, and push
the tag (`git push origin vX.Y.Z`) once the merge commit is the one tagged.

Both scripts ask GitHub whether CI passed on the commit; `SKIP_CI_CHECK=1`
skips that when GitHub is unreachable.

## After a release

`main` now builds against the published api module, with no `replace`. The
first change to `api/` after that needs the `replace` back, in the same pull
request:

```sh
go mod edit -replace=github.com/voltaire-app/voltaire/api/v2=./api
```

Without it the main module keeps compiling against the published api and the
new api code is invisible to it (CI fails on the first use of anything new).

## Checking packaging locally

`make snapshot` builds every artifact into `dist/` without publishing and runs
`scripts/check-dist.sh` over them.

## 2.0 only

The first 2.0 release has one-time steps around this process (the repository
transfer to `voltaire-app`, Pages, the plugin repository, archiving z13gui,
the AUR migration): `.claude/plans/voltaire-2.0-roadmap.md` and
`.claude/plans/voltaire-aur-playbook.md`. The api tag comes after the
transfer, since `api/v2.0.0` is only fetchable from the module path's final
home.
