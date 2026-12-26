package main

import (
	flaggy "github.com/vedadiyan/flaggy/pkg"
	"github.com/vedadiyan/protov/cmd/options"
)

type (
	// Options holds the commands of protov.
	Options struct {
		// Install installs protov for the current user.
		Install options.Install `long:"install" help:"installs protov for the current user"`
		// Pull gets protobuf files and templates from a repository.
		Pull options.Pull `long:"pull" help:"pulls protobuffer and template dependencies from a remote repository"`
		// Compile compiles protobuf files to Go.
		Compile options.Compile `long:"compile" help:"compiles one or more protobuffer file to Go"`
		// Module creates and builds modules.
		Module options.Module `long:"module" help:"module utility to build or containerize protobuffer files"`
		// Help shows the help.
		Help bool `long:"help" help:"shows help"`
	}
)

// Run prints the help, because no command was given.
func (x *Options) Run() error {
	flaggy.PrintHelp()
	return nil
}
