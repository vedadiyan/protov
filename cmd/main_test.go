package main

import (
	"os"
	"testing"
)

func TestMainFunction(t *testing.T) {
	args := os.Args
	defer func() { os.Args = args }()
	os.Args = []string{"protov", "module", "init", "--unknown"}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(dir)
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	main()

	if err := new(Options).Run(); err != nil {
		t.Fatal(err)
	}
}
