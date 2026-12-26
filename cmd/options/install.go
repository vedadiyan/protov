package options

import (
	"fmt"

	"github.com/vedadiyan/protov/internal/system/install"
)

// Install is the command that installs protov for the current user.
type Install struct {
}

// Run installs protov and prints the progress.
func (i *Install) Run() error {
	return install.Install(func(p string) { fmt.Printf("%s", p) })
}
