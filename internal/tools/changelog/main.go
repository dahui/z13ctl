// Command changelog checks CHANGELOG.md, prints one release's notes, and
// turns the Unreleased section into a release. The release scripts and
// workflows use it so that the GitHub release body, the changelog and the
// tag always say the same thing.
//
//	changelog check [file]
//	changelog notes <version> [file]
//	changelog release <version> <YYYY-MM-DD> [file]
//
// The file is Keep a Changelog 1.1.0: an "## [Unreleased]" section first,
// then "## [X.Y.Z] - YYYY-MM-DD" sections newest first, "### " subsections
// from the standard six, and one "[name]: url" link per section at the end.
//
// A pre-release (X.Y.Z-rc.1, -beta.2, ...) gets no section of its own: its
// notes are the Unreleased section as it stands, and the release that
// follows still releases all of it.
package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const defaultFile = "CHANGELOG.md"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "changelog:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: changelog check | notes <version> | release <version> <date>")
	}
	file := func(n int) string {
		if len(args) > n {
			return args[n]
		}
		return defaultFile
	}
	switch args[0] {
	case "check":
		c, err := load(file(1))
		if err != nil {
			return err
		}
		return c.check()
	case "notes":
		if len(args) < 2 {
			return errors.New("usage: changelog notes <version> [file]")
		}
		c, err := load(file(2))
		if err != nil {
			return err
		}
		notes, err := c.notes(strings.TrimPrefix(args[1], "v"))
		if err != nil {
			return err
		}
		fmt.Print(notes)
		return nil
	case "release":
		if len(args) < 3 {
			return errors.New("usage: changelog release <version> <YYYY-MM-DD> [file]")
		}
		path := file(3)
		c, err := load(path)
		if err != nil {
			return err
		}
		out, err := c.release(strings.TrimPrefix(args[1], "v"), args[2])
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte(out), 0o644)
	}
	return fmt.Errorf("unknown command %q", args[0])
}

var (
	headingRE = regexp.MustCompile(`^## \[([^\]]+)\](?: - (\d{4}-\d{2}-\d{2}))?$`)
	linkRE    = regexp.MustCompile(`^\[([^\]]+)\]: (\S+)$`)
	versionRE = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-[0-9A-Za-z.-]+)?$`)
	compareRE = regexp.MustCompile(`^(.+)/compare/(\S+)\.{3}HEAD$`)
)

// sectionKinds are Keep a Changelog's six, in its order.
var sectionKinds = []string{"Added", "Changed", "Deprecated", "Removed", "Fixed", "Security"}

const unreleased = "Unreleased"

type section struct {
	name string // "Unreleased" or a version
	date string // empty for Unreleased
	line int    // index of the heading line
	end  int    // index one past the section's last line
}

type changelog struct {
	lines    []string
	sections []section
	links    map[string]string // name → url
	linkAt   map[string]int    // name → line index
}

func load(path string) (*changelog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parse(string(b))
}

func parse(text string) (*changelog, error) {
	c := &changelog{
		lines:  strings.Split(strings.TrimRight(text, "\n"), "\n"),
		links:  map[string]string{},
		linkAt: map[string]int{},
	}
	firstLink := len(c.lines)
	for i, l := range c.lines {
		if m := linkRE.FindStringSubmatch(l); m != nil {
			if _, dup := c.links[m[1]]; dup {
				return nil, fmt.Errorf("line %d: a second link for [%s]", i+1, m[1])
			}
			c.links[m[1]] = m[2]
			c.linkAt[m[1]] = i
			firstLink = min(firstLink, i)
			continue
		}
		if !strings.HasPrefix(l, "## ") {
			continue
		}
		m := headingRE.FindStringSubmatch(l)
		if m == nil {
			return nil, fmt.Errorf("line %d: %q is not \"## [version] - YYYY-MM-DD\" or \"## [Unreleased]\"", i+1, l)
		}
		if n := len(c.sections); n > 0 {
			c.sections[n-1].end = i
		}
		c.sections = append(c.sections, section{name: m[1], date: m[2], line: i})
	}
	if n := len(c.sections); n > 0 {
		c.sections[n-1].end = firstLink
	}
	return c, nil
}

// body is a section's text between its heading and the next, trimmed.
func (c *changelog) body(s section) string {
	return strings.TrimSpace(strings.Join(c.lines[s.line+1:s.end], "\n"))
}

func (c *changelog) find(name string) (section, bool) {
	for _, s := range c.sections {
		if s.name == name {
			return s, true
		}
	}
	return section{}, false
}

func (c *changelog) check() error {
	var errs []error
	if len(c.sections) == 0 || c.sections[0].name != unreleased {
		errs = append(errs, errors.New("the first section must be ## [Unreleased]"))
	}
	seen := map[string]bool{}
	var prev section
	for i, s := range c.sections {
		if seen[s.name] {
			errs = append(errs, fmt.Errorf("line %d: [%s] appears twice", s.line+1, s.name))
		}
		seen[s.name] = true
		if _, ok := c.links[s.name]; !ok {
			errs = append(errs, fmt.Errorf("line %d: [%s] has no link reference", s.line+1, s.name))
		}
		errs = append(errs, c.checkSubsections(s)...)
		if s.name == unreleased {
			if i != 0 || s.date != "" {
				errs = append(errs, fmt.Errorf("line %d: [Unreleased] must come first and carry no date", s.line+1))
			}
			continue
		}
		if !versionRE.MatchString(s.name) {
			errs = append(errs, fmt.Errorf("line %d: %q is not a version X.Y.Z", s.line+1, s.name))
		}
		if _, err := time.Parse(time.DateOnly, s.date); err != nil {
			errs = append(errs, fmt.Errorf("line %d: [%s] needs a date YYYY-MM-DD", s.line+1, s.name))
		}
		if prev.name != "" && prev.name != unreleased {
			if compareVersions(prev.name, s.name) <= 0 {
				errs = append(errs, fmt.Errorf("line %d: [%s] comes after [%s]; newest first", s.line+1, s.name, prev.name))
			}
			if prev.date < s.date {
				errs = append(errs, fmt.Errorf("line %d: [%s] is dated after the release above it", s.line+1, s.name))
			}
		}
		if c.body(s) == "" {
			errs = append(errs, fmt.Errorf("line %d: [%s] is empty", s.line+1, s.name))
		}
		prev = s
	}
	for name, at := range c.linkAt {
		if !seen[name] {
			errs = append(errs, fmt.Errorf("line %d: link [%s] names no section", at+1, name))
		}
	}
	return errors.Join(errs...)
}

func (c *changelog) checkSubsections(s section) []error {
	var errs []error
	last := -1
	for i := s.line + 1; i < s.end; i++ {
		kind, ok := strings.CutPrefix(c.lines[i], "### ")
		if !ok {
			continue
		}
		at := indexOf(sectionKinds, kind)
		switch {
		case at < 0:
			errs = append(errs, fmt.Errorf("line %d: %q is not one of %s", i+1, kind, strings.Join(sectionKinds, ", ")))
		case at <= last:
			errs = append(errs, fmt.Errorf("line %d: ### %s is out of order or repeated (order: %s)", i+1, kind, strings.Join(sectionKinds, ", ")))
		default:
			last = at
		}
	}
	return errs
}

// notes is a release's section body, ready for a GitHub release, with a
// closing link to the full diff.
func (c *changelog) notes(version string) (string, error) {
	s, ok := c.find(version)
	if !ok && isPrerelease(version) {
		return c.prereleaseNotes(version)
	}
	if !ok {
		return "", fmt.Errorf("no ## [%s] section; run the release step first", version)
	}
	body := c.body(s)
	if body == "" {
		return "", fmt.Errorf("## [%s] is empty", version)
	}
	if url := c.links[version]; strings.Contains(url, "/compare/") {
		body += "\n\n**Full diff:** " + url
	}
	return body + "\n", nil
}

// prereleaseNotes are the Unreleased section's, under a line saying what
// they are, with a diff from the last release to the pre-release's tag.
func (c *changelog) prereleaseNotes(version string) (string, error) {
	if !versionRE.MatchString(version) {
		return "", fmt.Errorf("%q is not a version X.Y.Z-pre", version)
	}
	if len(c.sections) == 0 || c.sections[0].name != unreleased {
		return "", errors.New("no ## [Unreleased] section to take a pre-release's notes from")
	}
	body := c.body(c.sections[0])
	if body == "" {
		return "", errors.New("[Unreleased] is empty: a pre-release needs something in it")
	}
	if len(c.sections) > 1 {
		if latest := c.sections[1]; compareVersions(version, latest.name) <= 0 {
			return "", fmt.Errorf("%s is not newer than the latest release, %s", version, latest.name)
		}
	}
	base, _, _ := strings.Cut(version, "-")
	head := "**Pre-release of " + base + ".** The changes so far"
	m := compareRE.FindStringSubmatch(c.links[unreleased])
	if m != nil {
		head += ", since " + m[2]
	}
	notes := head + ":\n\n" + body
	if m != nil {
		notes += "\n\n**Full diff:** " + m[1] + "/compare/" + m[2] + "...v" + version
	}
	return notes + "\n", nil
}

// release turns [Unreleased] into [version] - date, leaves an empty
// [Unreleased] above it, and moves the link references along.
func (c *changelog) release(version, date string) (string, error) {
	if !versionRE.MatchString(version) {
		return "", fmt.Errorf("%q is not a version X.Y.Z", version)
	}
	if isPrerelease(version) {
		return "", fmt.Errorf("%s is a pre-release: it takes its notes from [Unreleased] and gets no section of its own", version)
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return "", fmt.Errorf("%q is not a date YYYY-MM-DD", date)
	}
	if err := c.check(); err != nil {
		return "", fmt.Errorf("fix the changelog first:\n%w", err)
	}
	if _, ok := c.find(version); ok {
		return "", fmt.Errorf("[%s] is already in the changelog", version)
	}
	u := c.sections[0]
	if c.body(u) == "" {
		return "", errors.New("[Unreleased] is empty: nothing to release")
	}
	if len(c.sections) > 1 {
		if latest := c.sections[1]; compareVersions(version, latest.name) <= 0 {
			return "", fmt.Errorf("%s is not newer than the latest release, %s", version, latest.name)
		}
	}
	m := compareRE.FindStringSubmatch(c.links[unreleased])
	if m == nil {
		return "", fmt.Errorf("the [Unreleased] link %q is not <repo>/compare/<tag>...HEAD", c.links[unreleased])
	}
	repo, prevTag := m[1], m[2]
	tag := "v" + version

	var out []string
	for i, l := range c.lines {
		switch i {
		case u.line:
			out = append(out, l, "", "## ["+version+"] - "+date)
		case c.linkAt[unreleased]:
			out = append(out,
				"[Unreleased]: "+repo+"/compare/"+tag+"...HEAD",
				"["+version+"]: "+repo+"/compare/"+prevTag+"..."+tag)
		default:
			out = append(out, l)
		}
	}
	text := strings.Join(out, "\n") + "\n"
	next, err := parse(text)
	if err == nil {
		err = next.check()
	}
	if err != nil {
		return "", fmt.Errorf("the released changelog does not check (a bug in this tool): %w", err)
	}
	return text, nil
}

func isPrerelease(version string) bool {
	return strings.Contains(version, "-")
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// compareVersions orders X.Y.Z[-pre] versions: a pre-release sorts before
// its release, and two pre-releases of one version compare as strings.
func compareVersions(a, b string) int {
	ma, mb := versionRE.FindStringSubmatch(a), versionRE.FindStringSubmatch(b)
	if ma == nil || mb == nil {
		return strings.Compare(a, b)
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(ma[i])
		y, _ := strconv.Atoi(mb[i])
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	pa, _, _ := strings.Cut(a, "-")
	pb, _, _ := strings.Cut(b, "-")
	preA, preB := strings.TrimPrefix(a, pa), strings.TrimPrefix(b, pb)
	switch {
	case preA == preB:
		return 0
	case preA == "":
		return 1
	case preB == "":
		return -1
	}
	return strings.Compare(preA, preB)
}
