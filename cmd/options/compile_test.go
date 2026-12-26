package options_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vedadiyan/protov/cmd/options"
)

const users = `syntax = "proto3";
option go_package = "example.com/users";
message User { string name = 1; repeated User friends = 2; }`

func TestCompile_Run(t *testing.T) {
	if _, err := exec.LookPath("goimports"); err != nil {
		t.Skip("goimports is not installed")
	}
	dir := t.TempDir()
	valid := filepath.Join(dir, "users.proto")
	invalid := filepath.Join(dir, "invalid.proto")
	for file, content := range map[string]string{valid: users, invalid: "message {"} {
		if err := os.WriteFile(file, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name    string
		files   []string
		output  string
		wantErr bool
	}{
		{name: "basic", files: []string{valid}, output: dir},
		{name: "no files", output: dir, wantErr: true},
		{name: "no output", files: []string{valid}, wantErr: true},
		{name: "missing file", files: []string{filepath.Join(dir, "missing.proto")}, output: dir, wantErr: true},
		{name: "invalid file", files: []string{invalid}, output: dir, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := options.Compile{Files: tt.files, Output: tt.output}
			if err := c.Run(); (err != nil) != tt.wantErr {
				t.Fatalf("Run() = %v, want an error: %t", err, tt.wantErr)
			}
		})
	}

	code, err := os.ReadFile(filepath.Join(dir, "example.com", "users", "users.pb.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "Friends []User") {
		t.Fatalf("got\n%s", code)
	}
}

// The packages that a module imports are generated too.
func TestBuildSource(t *testing.T) {
	if _, err := exec.LookPath("goimports"); err != nil {
		t.Skip("goimports is not installed")
	}
	dir := t.TempDir()
	for name, content := range map[string]string{
		"app.proto":   `syntax = "proto3"; package app; option go_package = "example.com/app/app"; import "types.proto"; message App { types.Address address = 1; }`,
		"types.proto": `syntax = "proto3"; package types; option go_package = "shared/types"; import "geo.proto"; message Address { geo.Point point = 1; Zip zip = 2; } message Zip { string code = 1; }`,
		"geo.proto":   `syntax = "proto3"; package geo; option go_package = "shared/geo"; message Point { double lat = 1; }`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "out")
	config := &options.Config{Modules: []options.ModuleConfig{{
		Name: "app", Destination: out, Mod: "example.com/app", GoVersion: "1.23.0", ProtoFiles: []string{filepath.Join(dir, "app.proto")},
	}}}
	if err := options.Build(config, true); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"app/app.pb.go":                    `"example.com/app/autogen/shared/types"`,
		"autogen/shared/types/types.pb.go": "type Zip struct",
		"autogen/shared/geo/geo.pb.go":     "type Point struct",
	} {
		code, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		if !strings.Contains(string(code), want) {
			t.Errorf("%s does not contain %s", file, want)
		}
	}
}
