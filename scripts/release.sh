#!/usr/bin/env bash
# release.sh — cut a release on this machine. It checks, commits and tags;
# pushing stays a separate step you run yourself, and the tag push is what
# starts the release workflow. docs/releasing.md walks through it.
#
#   scripts/release.sh api  X.Y.Z   tag the api module as api/vX.Y.Z
#   scripts/release.sh prep X.Y.Z   release CHANGELOG.md's Unreleased section,
#                                   build against the published api module,
#                                   commit, and tag vX.Y.Z
#   scripts/release.sh prep X.Y.Z-rc.1
#                                   a pre-release (any -suffix: -rc.1, -beta.2):
#                                   tag only, with the Unreleased section as its
#                                   notes; no commit, the changelog, the api and
#                                   the replace stay as they are
#
# The api module must be tagged and pushed before prep when api/ has changed
# since its last tag: the main module's release builds against the published
# api, so plugins and the binaries see the same one.
#
# Environment: RELEASE_BRANCH (default main) is the branch releases are cut
# from; SKIP_CI_CHECK=1 skips asking GitHub whether CI passed on this commit.
set -euo pipefail

API_MOD=github.com/voltaire-app/voltaire/api/v2
BRANCH=${RELEASE_BRANCH:-main}

die() {
	echo "release: $*" >&2
	exit 1
}

usage() {
	sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
	exit 2
}

[ $# -eq 2 ] || usage
cmd=$1
version=${2#v}
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] || die "$2 is not a version X.Y.Z"

cd "$(git rev-parse --show-toplevel)"

# The tree is clean, on the release branch, and exactly what origin has.
preflight() {
	[ -z "$(git status --porcelain)" ] || die "the working tree has changes; commit or remove them first"
	[ "$(git branch --show-current)" = "$BRANCH" ] || die "releases are cut from $BRANCH (RELEASE_BRANCH overrides)"
	git fetch --quiet --tags origin "$BRANCH"
	[ "$(git rev-parse HEAD)" = "$(git rev-parse "origin/$BRANCH")" ] ||
		die "$BRANCH is not the same commit as origin/$BRANCH; pull or push first"
	if [ "${SKIP_CI_CHECK:-}" = 1 ]; then
		echo "Skipping the CI check (SKIP_CI_CHECK=1)."
		return
	fi
	command -v gh >/dev/null || die "gh is needed to check CI on this commit (SKIP_CI_CHECK=1 skips it)"
	local result
	result=$(gh run list --commit "$(git rev-parse HEAD)" --workflow ci.yml \
		--json status,conclusion -q '.[0] | "\(.status) \(.conclusion)"' 2>/dev/null || true)
	[ "$result" = "completed success" ] ||
		die "CI has not passed on this commit (got: ${result:-no run}); wait for it, or SKIP_CI_CHECK=1"
}

tag_free() {
	git rev-parse -q --verify "refs/tags/$1" >/dev/null && die "tag $1 already exists here"
	git ls-remote --exit-code --tags origin "refs/tags/$1" >/dev/null && die "tag $1 already exists on origin"
	return 0
}

last_api_tag() {
	git tag -l 'api/v*' --sort=-v:refname | head -n1
}

api_changed_since() {
	[ -z "$1" ] || ! git diff --quiet "$1" HEAD -- api/
}

# The version of the api module the main module requires.
api_required() {
	go list -m -f '{{.Version}}' "$API_MOD"
}

cmd_api() {
	preflight
	local tag=api/v$version last major
	tag_free "$tag"
	last=$(last_api_tag)
	api_changed_since "$last" || die "api/ has not changed since $last; nothing to tag"

	# The major version is part of the module path (/v2): a tag of another
	# major would never be found under it.
	major=${API_MOD##*/v}
	[ "${version%%.*}" = "$major" ] || die "$API_MOD only takes v$major.x.y tags"

	# The main module must already require this version, so that prep can
	# drop the replace without changing what it builds against.
	[ "$(api_required)" = "v$version" ] ||
		die "go.mod requires $API_MOD $(api_required), not v$version; run
  go mod edit -require=$API_MOD@v$version
and merge that first"

	(cd api && go vet ./... && go test ./...)
	git tag -a "$tag" -m "api v$version"
	cat <<-EOF

		Tagged $tag at $(git rev-parse --short HEAD). Push it, then cut the release:

		  git push origin $tag
		  scripts/release.sh prep <version>
	EOF
}

# A pre-release is a tag on the current commit: GitHub marks it a
# pre-release, the AUR skips it, and it builds against ./api through the
# replace, so the api needs no tag of its own yet.
cmd_prerelease() {
	preflight
	local tag=v$version base=${version%%-*}
	tag_free "$tag"
	git rev-parse -q --verify "refs/tags/v$base" >/dev/null && die "v$base is already released; a pre-release of it comes too late"
	notes=$(mktemp)
	trap 'rm -f "${notes:-}"' EXIT
	go run ./internal/tools/changelog notes "$version" >"$notes"
	git tag -a "$tag" -F "$notes"
	cat <<-EOF

		Tagged pre-release $tag at $(git rev-parse --short HEAD), with the
		Unreleased notes. Review it with
		  git show $tag
		then push the tag; it starts the release (no AUR for a pre-release):

		  git push origin $tag
	EOF
}

cmd_prep() {
	if [[ $version == *-* ]]; then
		cmd_prerelease
		return
	fi
	preflight
	local tag=v$version last today
	tag_free "$tag"

	last=$(last_api_tag)
	api_changed_since "$last" && die "api/ has changed since ${last:-its last tag}; tag it first:
  scripts/release.sh api <version>"
	git ls-remote --exit-code --tags origin "refs/tags/$last" >/dev/null ||
		die "$last is not on origin yet: git push origin $last"
	[ "$(api_required)" = "${last#api/}" ] ||
		die "go.mod requires $API_MOD $(api_required), but the api's last tag is $last"

	# Anything that fails from here leaves the files as they were. After the
	# commit they match HEAD, so this is a no-op on success.
	notes=$(mktemp)
	trap 'git checkout --quiet -- go.mod go.sum CHANGELOG.md; rm -f "${notes:-}"' EXIT

	# Build against the published api module rather than ./api, fetched from
	# the repository itself (no proxy), as a plugin author's build will be.
	if [ -n "$(go list -m -f '{{if .Replace}}x{{end}}' "$API_MOD")" ]; then
		go mod edit -dropreplace="$API_MOD"
		echo "Dropped the replace for $API_MOD."
	fi
	GOPROXY=direct GOFLAGS=-mod=mod go mod tidy
	CGO_ENABLED=0 go build -o /dev/null .
	go mod tidy -diff

	today=$(date -u +%F)
	go run ./internal/tools/changelog release "$version" "$today"
	go run ./internal/tools/changelog notes "$version" >"$notes"

	git add CHANGELOG.md go.mod go.sum
	git commit --quiet -m "chore(release): $tag"
	git tag -a "$tag" -F "$notes"
	cat <<-EOF

		Committed and tagged $tag ($today). Review it with
		  git show --stat HEAD && git show $tag
		then push the commit and the tag together; the tag starts the release:

		  git push --atomic origin $BRANCH $tag
	EOF
}

case $cmd in
api) cmd_api ;;
prep) cmd_prep ;;
*) usage ;;
esac
