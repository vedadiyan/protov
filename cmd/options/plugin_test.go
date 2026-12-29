package options_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/vedadiyan/protov/cmd/options"
)

const (
	// planProto is a service whose implementation is in a plugin.
	planProto = `syntax = "proto3";
option go_package = "plans";
message Plan { string id = 1; string name = 2; }
service Plans {
  // @pattern POST /plans/get
  // @error not_found 404
  rpc Get(Plan) returns (Plan);
}
service Nothing {}`

	// planMain calls the handler without a network, and prints what it answers.
	planMain = `package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/vedadiyan/vapor"
	"github.com/vedadiyan/vedio"
	"github.com/vedadiyan/vrpc"
	{{range .}}
	_ "example.com/app/{{.FilePath}}"
	{{end}}
)

type request struct {
	vapor.Request
	id string
}

func (r request) Content() io.ReadCloser {
	return io.NopCloser(strings.NewReader(fmt.Sprintf(` + "`{\"id\":%q}`" + `, r.id)))
}

func main() {
	handler, err := vedio.Resolve[vrpc.HandlerFunc](vedio.WithName("plans.get"))
	if err != nil {
		panic(err)
	}
	for _, id := range []string{"1", "2"} {
		out := handler(request{Request: empty{}, id: id})
		fmt.Println(out.Status(), string(out.Content()))
	}
}
`

	// planRequest is an empty request.
	planRequest = `package main

import (
	"context"

	"github.com/vedadiyan/vapor"
)

type empty struct{ vapor.Request }

func (empty) Headers() vapor.KeyValue  { return nil }
func (empty) Params() vapor.ParamStore { return nil }
func (empty) Context() context.Context { return context.Background() }
func (empty) ID() string               { return "" }
`

	// planPlugin is the plugin. It has its own types.
	planPlugin = `package main

import (
	"github.com/vedadiyan/vedio"
	"github.com/vedadiyan/vrpc"
)

type plan struct{ Id, Name, Secret string }

func get(in plan) (*plan, error) {
	if in.Id != "1" {
		return nil, vrpc.NewError("not_found", "no plan")
	}
	return &plan{Id: in.Id, Name: "Basic", Secret: "s"}, nil
}

func init() {
	if err := vedio.RegisterAnnonymous[func(plan) (*plan, error)](
		vedio.WithName("Plans.Get"),
		vedio.WithGenerator(func() (func(plan) (*plan, error), error) { return get, nil }),
	); err != nil {
		panic(err)
	}
}

func main() {}
`

	// planRequires lists the modules that the program and the plugin share.
	planRequires = "github.com/vedadiyan/protolizer v1.3.0\ngithub.com/vedadiyan/vapor v1.1.0\ngithub.com/vedadiyan/vedio v1.1.0\ngithub.com/vedadiyan/vrpc v1.0.0\n"
)

// buildPlugin builds planPlugin.
func buildPlugin(t *testing.T, dir string) string {
	t.Helper()
	write(t, filepath.Join(dir, "main.go"), planPlugin)
	write(t, filepath.Join(dir, "go.mod"), "module example.com/plugin\n\ngo 1.27.0\n\nrequire (\n"+planRequires+")\n")
	for _, args := range [][]string{{"mod", "tidy"}, {"build", "-buildmode=plugin", "-trimpath", "-o", "plans.so", "."}} {
		if err := options.Exec("go", dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "plans.so")
}

// The plugin registers the service in the vedio container of the program, before
// the handler is registered.
func TestModuleBuild_Plugins(t *testing.T) {
	if testing.Short() {
		t.Skip("may download modules")
	}
	if runtime.GOOS == "windows" {
		t.Skip("Go does not support plugins on Windows")
	}
	need(t, "goimports", "go", "gcc")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("CGO_ENABLED", "1")
	dir := t.TempDir()
	useDirectory(t, dir)
	buildPlugin(t, "plugin")
	write(t, "plans.proto", planProto)
	mainTemplate := write(t, filepath.Join(dir, "main.go.tmpl"), planMain)
	requestTemplate := write(t, filepath.Join(dir, "request.go.tmpl"), planRequest)
	config := `modules:
  - name: app
    destination: out
    mod: example.com/app
    go: 1.27.0
    protos: [plans.proto]
    dependencies: [` + strings.ReplaceAll(strings.TrimSpace(planRequires), "\n", ", ") + `]
    mainTemplate: [` + mainTemplate + `, ` + requestTemplate + `]
    buildFlags: ["-ldflags=-s -w"]
    plugins: [plugin/plans.so]
`
	write(t, options.ConfigFilename, config)
	if err := (&options.ModuleBuild{}).Run(); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(filepath.Join(dir, "out", "app")).CombinedOutput()
	if want := "200 {\"id\":\"1\",\"name\":\"Basic\"}\n404 no plan\n"; err != nil || string(out) != want {
		t.Errorf("got %s, %v, want %s", out, err, want)
	}

	dockerfile := filepath.Join(dir, "copy")
	builder := write(t, filepath.Join(dir, "builder.sh"), "#!/bin/sh\ncp Dockerfile "+dockerfile+"\ntest -x lib/plans.so && test ! -e plans.so\n")
	if err := os.Chmod(builder, 0755); err != nil {
		t.Fatal(err)
	}
	if err := (&options.ModuleDockerize{Tag: "app:1", Builder: &builder}).Run(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dockerfile); err != nil || !strings.Contains(string(got), "FROM "+options.PluginImage+"\n") {
		t.Errorf("Dockerfile = %s, %v", got, err)
	}

	if err := (&options.ModuleBuild{Source: true}).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join("out", "lib", "plans.so")); err != nil {
		t.Errorf("source code: %v", err)
	}
	if err := os.RemoveAll("out"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("plugin/plans.so"); err != nil {
		t.Fatal(err)
	}
	if err := (&options.ModuleBuild{}).Run(); !errors.Is(err, options.ErrInvalidPlugin) {
		t.Errorf("missing plugin: got %v", err)
	}
	// Source code can be generated before there is a plugin.
	if err := (&options.ModuleBuild{Source: true}).Run(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join("out", "lib")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no plugins: got %v", err)
	}
}

func TestModuleConfig_ValidatesPlugins(t *testing.T) {
	for name, tt := range map[string]struct {
		goos    string
		plugins []string
		valid   bool
	}{
		"none":         {"windows", nil, true},
		"two":          {"linux", []string{"a/a.so", "b.so"}, true},
		"windows":      {"windows", []string{"a.so"}, false},
		"same name":    {"linux", []string{"a/a.so", "b/a.so"}, false},
		"no extension": {"linux", []string{"a"}, false},
		"empty":        {"linux", []string{""}, false},
	} {
		module := options.ModuleConfig{Name: "a", Destination: "out", Mod: "example.com/a", GoVersion: "1.27.0", Plugins: tt.plugins, Environment: map[string]string{"GOOS": tt.goos}}
		if err := module.Validate(); (err == nil) != tt.valid || !tt.valid && !errors.Is(err, options.ErrInvalidPlugin) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// The generated code loads the plugins with and without vRPC.
func TestModuleBuild_RPC(t *testing.T) {
	need(t, "goimports")
	dir := t.TempDir()
	useDirectory(t, dir)
	write(t, "plans.proto", planProto)
	for rpc, vrpc := range map[string]bool{"": true, "vrpc": true, "none": false} {
		write(t, options.ConfigFilename, fmt.Sprintf(`modules:
  - name: app
    destination: out
    mod: example.com/app
    go: 1.27.0
    rpc: %s
    protos: [plans.proto]
    environment: {GOOS: linux}
    plugins: [plans.so]
`, rpc))
		if err := (&options.ModuleBuild{Source: true}).Run(); err != nil {
			t.Fatal(err)
		}
		service, err := os.ReadFile(filepath.Join("out", "plans", "plans.pb.go"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(service), "vrpc") != vrpc || strings.Contains(string(service), "func BuildPlans(") == vrpc ||
			!strings.Contains(string(service), `[]string{"plans.so"}`) || strings.Contains(string(service), "vedio.") {
			t.Errorf("rpc %q: got\n%s", rpc, service)
		}
	}
}

func TestCompile_RPC(t *testing.T) {
	need(t, "goimports")
	dir := t.TempDir()
	file := write(t, filepath.Join(dir, "plans.proto"), planProto)
	if err := (&options.Compile{Files: []string{file}, Output: dir, RPC: "none"}).Run(); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(filepath.Join(dir, "plans", "plans.pb.go"))
	if err != nil || strings.Contains(string(code), "vrpc") || !strings.Contains(string(code), "type PlansServer interface") {
		t.Errorf("got %s, %v", code, err)
	}
	if err := (&options.Compile{Files: []string{file}, Output: dir, RPC: "None"}).Run(); err == nil {
		t.Error("unknown value: expected an error")
	}
	module := options.ModuleConfig{Name: "a", Destination: "out", Mod: "example.com/a", GoVersion: "1.27.0", RPC: "grpc"}
	if err := module.Validate(); !errors.Is(err, options.ErrInvalidConfig) {
		t.Errorf("unknown value in a module: got %v", err)
	}
}
