# fakehw: an example voltaire plugin

A plugin whose "hardware" is plain files under a directory the device file
gives it (`params.root`). It serves fans, power limits, a battery and four
toggles: a switch (`glow`), a choice and a range a custom profile can carry
(`epp`, `min_freq`), and a read-only value (`driver`). Every file is named
in the comment at the top of `main.go`.

It is the plugin voltaire's own integration test runs
(`internal/daemon/fakehw_test.go`), and a starting point for writing one:
the SDK is `github.com/voltaire-app/voltaire/api/v2/plugin`, documented on the
site's plugin page.

## Trying it

```sh
mkdir -p ~/.config/voltaire/plugins/fakehw/bin
cp plugin.toml ~/.config/voltaire/plugins/fakehw/
go build -o ~/.config/voltaire/plugins/fakehw/bin/fakehw .
voltaire plugins check ~/.config/voltaire/plugins/fakehw
```

Its device file (`devices/fake-machine.toml`) describes a machine that does
not exist. To see its controls on your own machine without giving it your
fans, add it as a feature plugin with an overlay instead:

```toml
# ~/.config/voltaire/devices/fakehw.toml
[device]
extends = "asus-rog-flow-z13-2025"   # your machine's device file id

[toggles]
plugins = ["fakehw"]
[toggles.plugin_params.fakehw]
root = "/tmp/fakehw"
```

The daemon takes the plugin and the overlay up by itself within a few seconds
(`voltaire reload` does it at once); then look at `voltaire feature --list`
or the Settings tab. Remove the overlay to undo it, the same way.
