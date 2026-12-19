module github.com/voltaire-app/voltaire/v2

go 1.26.0

require (
	github.com/coreos/go-systemd/v22 v22.7.0
	github.com/holoplot/go-evdev v0.0.0-20260909133534-d873ed210bda
	github.com/spf13/cobra v1.10.2
)

require github.com/godbus/dbus/v5 v5.2.4

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/cilium/ebpf v0.22.0
	github.com/diamondburned/gotk4-layer-shell/pkg v0.0.0-20240109211357-6efa9f6dc438
	github.com/diamondburned/gotk4/pkg v0.4.1
	go.yaml.in/yaml/v3 v3.0.4
)

require golang.org/x/sync v0.25.0 // indirect

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.1.0
	github.com/voltaire-app/voltaire/api/v2 v2.0.0
	golang.org/x/sys v0.50.0
)

// The api module is unpublished until the v2.0.0 release; drop this directive
// when tagging (see the release workflow in CLAUDE.md).
replace github.com/voltaire-app/voltaire/api/v2 => ./api
