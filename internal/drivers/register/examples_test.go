package register

// examples_test.go — the developer guide's worked examples are files in
// examples/, compiled, vetted and tested like the rest of the tree; this
// keeps the pages showing exactly those files. A code block preceded by
// <!-- file: PATH --> must be PATH, byte for byte.

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

const repoRoot = "../../../"

// exampleFiles is every example a page shows whole. A new one is added here
// and marked on its page; a file dropped from a page fails until removed.
var exampleFiles = []string{
	"examples/drivers/intel/paths.go",
	"examples/drivers/intel/intel.go",
	"examples/drivers/intel/main_test.go",
	"examples/drivers/intel/intel_test.go",
	"examples/plugins/gpu-perf/plugin.toml",
	"examples/plugins/gpu-perf/main.go",
	"examples/plugins/ec-fans/plugin.toml",
	"examples/plugins/ec-fans/devices/example-ec-handheld.toml",
	"examples/plugins/ec-fans/main.go",
}

var exampleBlock = regexp.MustCompile("(?s)<!-- file: (\\S+) -->\n```\\w*\n(.*?)\n```\n")

func TestDocExamplesAreTheFilesInExamples(t *testing.T) {
	var shown []string
	for _, page := range []string{"website/docs/dev/writing-a-driver.md", "website/docs/dev/plugins.md"} {
		raw, err := os.ReadFile(repoRoot + page)
		if err != nil {
			t.Fatal(err)
		}
		if n, m := strings.Count(string(raw), "<!-- file: "), len(exampleBlock.FindAllIndex(raw, -1)); n != m {
			t.Errorf("%s: %d file markers but %d of them are directly before a code block", page, n, m)
		}
		for _, m := range exampleBlock.FindAllSubmatch(raw, -1) {
			path, block := string(m[1]), string(m[2])+"\n"
			shown = append(shown, path)
			file, err := os.ReadFile(repoRoot + path)
			if err != nil {
				t.Errorf("%s shows %s, which does not exist: %v", page, path, err)
				continue
			}
			if string(file) != block {
				t.Errorf("%s shows %s, and the block differs from the file: change both", page, path)
			}
		}
	}
	for _, f := range exampleFiles {
		if !slices.Contains(shown, f) {
			t.Errorf("%s is not shown whole on any page (or its marker is missing)", f)
		}
	}
	for _, f := range shown {
		if !slices.Contains(exampleFiles, f) {
			t.Errorf("a page shows %s, which exampleFiles does not list", f)
		}
	}
}

// The example plugins load as voltaire loads a plugin, and the capability
// plugin's device file parses and validates: what `voltaire plugins check`
// would say, without the binaries.
func TestExamplePluginsLoad(t *testing.T) {
	for _, id := range []string{"gpu-perf", "ec-fans", "fakehw"} {
		if _, err := plugin.Load(repoRoot+"examples/plugins/"+id, false); err != nil {
			t.Errorf("%s: %v", id, err)
		}
	}
	raw, err := os.ReadFile(repoRoot + "examples/plugins/ec-fans/devices/example-ec-handheld.toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := device.ParseConfig(raw); err != nil {
		t.Errorf("the ec-fans device file: %v", err)
	}
}
