package plugin_test

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

// glow is a feature plugin: one switch, kept in a sysfs-style file whose
// directory the device file gives as params.root.
type glow struct{ root string }

func (g *glow) Get(id string) (int, error) {
	if id != "glow" {
		return 0, plugin.ErrUnsupported
	}
	b, err := os.ReadFile(g.root + "/glow")
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(string(b)) == "1" {
		return 1, nil
	}
	return 0, nil
}

func (g *glow) Set(id string, v int) error {
	if id != "glow" {
		return plugin.ErrUnsupported
	}
	return os.WriteFile(g.root+"/glow", []byte(fmt.Sprintln(v)), 0o644)
}

// A plugin serving one feature. Init reads where its hardware is from the
// device file and describes the feature; Serve does the rest.
func Example() {
	g := &glow{}
	err := plugin.Serve(&plugin.Plugin{
		ID: "glow",
		Init: func(h plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
			root, _ := h.Classes[plugin.ClassToggles].Params["root"].(string)
			if root == "" {
				return plugin.Describe{}, fmt.Errorf("the device file gives no params.root")
			}
			g.root = root
			return plugin.Describe{Toggles: []plugin.ToggleSpec{{
				ID: "glow", Label: "Logo glow", Kind: plugin.KindBool,
				Description: "Lights the logo on the lid.",
			}}}, nil
		},
		Toggles: g,
	})
	if err != nil {
		log.Fatal(err)
	}
}
