package main

import (
	"os"
	"strings"
	"testing"
)

const sample = `# Changelog

## [Unreleased]

Intro.

### Added

- A thing.

## [1.1.0] - 2026-03-01

### Fixed

- A bug.

## [1.0.0] - 2026-02-01

### Added

- Everything.

[Unreleased]: https://example.com/r/compare/v1.1.0...HEAD
[1.1.0]: https://example.com/r/compare/v1.0.0...v1.1.0
[1.0.0]: https://example.com/r/releases/tag/v1.0.0
`

func mustParse(t *testing.T, text string) *changelog {
	t.Helper()
	c, err := parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The repository's own changelog is what the release workflow reads, so
// make test keeps it well-formed.
func TestTheRepositoryChangelogChecks(t *testing.T) {
	c, err := load("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.check(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckAcceptsTheSample(t *testing.T) {
	if err := mustParse(t, sample).check(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckRefuses(t *testing.T) {
	cases := map[string]struct{ from, to, want string }{
		"unknown subsection":    {"### Fixed", "### Bugs", `"Bugs" is not one of`},
		"subsection order":      {"### Fixed\n\n- A bug.", "### Security\n\n- x\n\n### Fixed\n\n- A bug.", "out of order"},
		"missing link":          {"[1.0.0]: https://example.com/r/releases/tag/v1.0.0\n", "", "[1.0.0] has no link"},
		"orphan link":           {"[1.0.0]: https", "[0.9.0]: https://x\n[1.0.0]: https", "link [0.9.0] names no section"},
		"versions out of order": {"## [1.1.0] - 2026-03-01", "## [0.9.0] - 2026-03-01", "newest first"},
		"dates out of order":    {"## [1.0.0] - 2026-02-01", "## [1.0.0] - 2026-04-01", "dated after"},
		"no date":               {"## [1.0.0] - 2026-02-01", "## [1.0.0]", "needs a date"},
		"empty release":         {"### Fixed\n\n- A bug.\n", "", "[1.1.0] is empty"},
		"unreleased not first":  {"## [Unreleased]\n\nIntro.\n\n### Added\n\n- A thing.\n\n", "", "must be ## [Unreleased]"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			text := strings.Replace(sample, tc.from, tc.to, 1)
			if text == sample {
				t.Fatal("the case changed nothing")
			}
			c, err := parse(text)
			if err == nil {
				err = c.check()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

func TestABadHeadingIsAParseError(t *testing.T) {
	if _, err := parse(strings.Replace(sample, "## [1.0.0] - 2026-02-01", "## 1.0.0", 1)); err == nil {
		t.Fatal("a heading without brackets parsed")
	}
}

func TestNotes(t *testing.T) {
	c := mustParse(t, sample)
	got, err := c.notes("1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	want := "### Fixed\n\n- A bug.\n\n**Full diff:** https://example.com/r/compare/v1.0.0...v1.1.0\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// The first release has no compare link, so no diff line.
	if got, _ := c.notes("1.0.0"); strings.Contains(got, "Full diff") {
		t.Fatalf("got %q", got)
	}
	if _, err := c.notes("2.0.0"); err == nil {
		t.Fatal("notes for a missing version")
	}
	if _, err := c.notes(unreleased); err != nil {
		t.Fatal("Unreleased has notes too:", err)
	}
}

func TestRelease(t *testing.T) {
	got, err := mustParse(t, sample).release("1.2.0", "2026-04-01")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"## [Unreleased]\n\n## [1.2.0] - 2026-04-01\n\nIntro.\n\n### Added\n\n- A thing.\n\n## [1.1.0]",
		"[Unreleased]: https://example.com/r/compare/v1.2.0...HEAD\n[1.2.0]: https://example.com/r/compare/v1.1.0...v1.2.0\n[1.1.0]:",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	// A second release with nothing new is refused.
	if _, err := mustParse(t, got).release("1.3.0", "2026-05-01"); err == nil || !strings.Contains(err.Error(), "nothing to release") {
		t.Fatalf("got %v", err)
	}
}

func TestReleaseRefuses(t *testing.T) {
	c := mustParse(t, sample)
	for _, tc := range []struct{ version, date, want string }{
		{"1.1.0", "2026-04-01", "already in the changelog"},
		{"1.0.5", "2026-04-01", "not newer"},
		{"1.2", "2026-04-01", "not a version"},
		{"1.2.0", "April", "not a date"},
	} {
		if _, err := c.release(tc.version, tc.date); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("release(%s, %s): got %v, want %q", tc.version, tc.date, err, tc.want)
		}
	}
}

func TestRunWritesTheRelease(t *testing.T) {
	path := t.TempDir() + "/CHANGELOG.md"
	if err := os.WriteFile(path, []byte(sample), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"release", "v1.2.0", "2026-04-01", path}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "## [1.2.0] - 2026-04-01") {
		t.Fatalf("not written:\n%s", b)
	}
	if err := run([]string{"check", path}); err != nil {
		t.Fatal(err)
	}
}

func TestCompareVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"2.0.0", "1.4.5", 1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0-beta", "2.0.0", -1},
		{"2.0.0-beta.2", "2.0.0-beta.1", 1},
		{"1.0.0", "1.0.0", 0},
	} {
		if got := compareVersions(tc.a, tc.b); got != tc.want {
			t.Errorf("compareVersions(%s, %s) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestAPrereleaseTakesTheUnreleasedNotes(t *testing.T) {
	c := mustParse(t, sample)
	got, err := c.notes("2.0.0-rc.1")
	if err != nil {
		t.Fatal(err)
	}
	want := "**Pre-release of 2.0.0.** The changes so far, since v1.1.0:\n\n" +
		"Intro.\n\n### Added\n\n- A thing.\n\n" +
		"**Full diff:** https://example.com/r/compare/v1.1.0...v2.0.0-rc.1\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// A pre-release with a section of its own uses that.
	withOwn := strings.Replace(sample, "## [1.1.0] - 2026-03-01", "## [1.2.0-beta.1] - 2026-03-15\n\n### Added\n\n- Beta.\n\n## [1.1.0] - 2026-03-01", 1) +
		"[1.2.0-beta.1]: https://example.com/r/compare/v1.1.0...v1.2.0-beta.1\n"
	if got, err := mustParse(t, withOwn).notes("1.2.0-beta.1"); err != nil || !strings.Contains(got, "- Beta.") {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestPrereleaseNotesRefuse(t *testing.T) {
	c := mustParse(t, sample)
	if _, err := c.notes("1.0.5-rc.1"); err == nil || !strings.Contains(err.Error(), "not newer") {
		t.Fatalf("an older pre-release: %v", err)
	}
	empty := strings.Replace(sample, "Intro.\n\n### Added\n\n- A thing.\n\n", "", 1)
	if _, err := mustParse(t, empty).notes("2.0.0-rc.1"); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("an empty Unreleased: %v", err)
	}
}

func TestAPrereleaseIsNotReleasedIntoTheChangelog(t *testing.T) {
	if _, err := mustParse(t, sample).release("2.0.0-rc.1", "2026-04-01"); err == nil || !strings.Contains(err.Error(), "is a pre-release") {
		t.Fatalf("got %v", err)
	}
}
