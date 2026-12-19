// voltaire controls power, fans, lighting and firmware settings on the
// handhelds and laptops its device files describe (internal/device/devices).
// This is the CLI and daemon binary; voltaire-gui is the drawer. `voltaire
// --help` lists the commands.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/voltaire-app/voltaire/v2/cmd"
	"github.com/voltaire-app/voltaire/v2/internal/device"
)

// exitUnsupported is the status for a machine no device file matches
// (sysexits' EX_CONFIG). voltaire.service names it in
// RestartPreventExitStatus, so systemd does not restart a daemon that can
// only refuse again.
const exitUnsupported = 78

func main() {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		if errors.Is(err, device.ErrUnknownDevice) {
			os.Exit(exitUnsupported)
		}
		os.Exit(1)
	}
}
