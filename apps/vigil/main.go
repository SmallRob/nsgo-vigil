// Command Vigil is the desktop app for monitoring and tuning servers and
// personal computers. It combines the local optimization toolkit with the
// server monitoring client behind one NSGo shell.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	nsgo.Run(App,
		nsgo.WindowSize(1440, 900),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: 1120, MinHeight: 720}),
	)
}
