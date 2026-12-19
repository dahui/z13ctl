#!/usr/bin/env bash
# check-dist.sh — check what a goreleaser run put in dist/: the tarball and
# each package carry the files an install needs.
#
# goreleaser logs "no files matched" for a glob that matches nothing and
# carries on, which is how the 1.3.0 tarball shipped without its udev rules.
# This turns that into a failure. CI runs it after a snapshot build; run it
# locally after `make snapshot`. Needs bsdtar (libarchive), which reads all
# four formats.
set -euo pipefail

dist=${1:-dist}
status=0

# list ARTIFACT: the paths inside it, without a leading "./" or "/" (the rpm
# lists absolute paths, the others relative ones).
list() {
	case $1 in
	*.deb) bsdtar -xOf "$1" 'data.tar*' | bsdtar -tf - ;;
	*) bsdtar -tf "$1" ;;
	esac | sed -E 's|^\.?/||'
}

# need ARTIFACT PATH...: fail for each PATH the artifact lacks.
need() {
	local artifact=$1 contents p
	shift
	contents=$(list "$artifact")
	for p in "$@"; do
		if ! grep -qxF "$p" <<<"$contents"; then
			echo "MISSING from $(basename "$artifact"): $p"
			status=1
		fi
	done
}

# one PATTERN: the single artifact matching it.
one() {
	local matches=("$dist"/$1)
	if [ ${#matches[@]} -ne 1 ] || [ ! -e "${matches[0]}" ]; then
		echo "expected exactly one $1 in $dist, found: ${matches[*]}" >&2
		exit 1
	fi
	echo "${matches[0]}"
}

need "$(one 'voltaire_*_linux_amd64.tar.gz')" \
	voltaire \
	voltaire-gui \
	LICENSE \
	NOTICE \
	CHANGELOG.md \
	internal/gui/fonts/LICENSE-Inter.txt \
	contrib/systemd/user/voltaire.socket \
	contrib/systemd/user/voltaire.service \
	contrib/systemd/user/voltaire-gui.service \
	contrib/udev/99-voltaire-gamepad.rules \
	contrib/voltaire-gui.desktop

for pkg in "$(one '*.deb')" "$(one '*.rpm')" "$(one '*.pkg.tar.zst')"; do
	need "$pkg" \
		usr/bin/voltaire \
		usr/bin/voltaire-gui \
		usr/bin/z13ctl \
		usr/bin/z13gui \
		usr/lib/systemd/user/voltaire.socket \
		usr/lib/systemd/user/voltaire.service \
		usr/lib/systemd/user/voltaire-gui.service \
		usr/lib/udev/rules.d/99-voltaire-gamepad.rules \
		usr/share/applications/voltaire-gui.desktop \
		usr/share/licenses/voltaire/LICENSE \
		usr/share/licenses/voltaire/NOTICE \
		usr/share/licenses/voltaire/LICENSE-Inter.txt \
		usr/share/doc/voltaire/CHANGELOG.md
done

if [ $status -eq 0 ]; then
	echo "dist/ carries every file an install needs."
fi
exit $status
