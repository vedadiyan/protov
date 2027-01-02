package options_test

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
	"os"
	"path/filepath"
	"plugin"
	"strings"

	"github.com/vedadiyan/vapor"
	"github.com/vedadiyan/vedio"
	"github.com/vedadiyan/vrpc"
	{{range .}}
	"example.com/app/{{.FilePath}}"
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
	executable, err := os.Executable()
	if err != nil {
		panic(err)
	}
	if _, err := plugin.Open(filepath.Join(filepath.Dir(executable), "lib", "plans.so")); err != nil {
		panic(err)
	}
	if err := plans.RegisterPlans(); err != nil {
		panic(err)
	}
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
	planRequires = "github.com/vedadiyan/protolizer v1.3.0\ngithub.com/vedadiyan/vapor v1.1.0\ngithub.com/vedadiyan/vedio v1.1.0\ngithub.com/vedadiyan/vrpc v1.1.0\n"
)

// buildPlugin builds a plugin with the given code.
func buildPlugin(t *testing.T, dir string, code string) string {
	t.Helper()
	write(t, filepath.Join(dir, "main.go"), code)
	write(t, filepath.Join(dir, "go.mod"), "module example.com/plugin\n\ngo 1.27.0\n\nrequire (\n"+planRequires+")\n")
	for _, args := range [][]string{{"mod", "tidy"}, {"build", "-buildmode=plugin", "-trimpath", "-o", "plans.so", "."}} {
		if err := options.Exec("go", dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "plans.so")
}

// A main template loads the plugin and registers the handlers itself.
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
	buildPlugin(t, "plugin", planPlugin)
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

// twoServices adds a second service to planProto.
const twoServices = planProto + `
service Others {
  // @pattern POST /other/get
  rpc Get(Plan) returns (Plan);
}`

// otherProto has the second service in a package of its own.
const otherProto = `syntax = "proto3";
option go_package = "other";
message Other { string id = 1; string name = 2; }
service Others {
  // @pattern POST /other/get
  rpc Get(Other) returns (Other);
}`

// A module with plugins needs no template for its main program.
func TestModuleBuild_PluginsWithoutTemplate(t *testing.T) {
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
	t.Setenv("NATS_URL", "")

	withOther := strings.Replace(planPlugin, "func init() {\n", "func init() {\n	register(\"Plans.Get\")\n	register(\"Others.Get\")\n}\n\nfunc register(name string) {\n", 1)
	withOther = strings.Replace(withOther, `vedio.WithName("Plans.Get")`, "vedio.WithName(name)", 1)
	both := []string{"/plans/get", "/other/get"}
	for name, tt := range map[string]struct {
		protos []string
		plugin string
		paths  []string
	}{
		"path in the module": {[]string{strings.Replace(planProto, `"plans"`, `"example.com/app/api"`, 1)}, planPlugin, both[:1]},
		"two services":       {[]string{twoServices}, withOther, both},
		"two packages":       {[]string{planProto, otherProto}, withOther, both},
		"two files":          {[]string{planProto, strings.Replace(otherProto, `"other"`, `"plans"`, 1)}, withOther, both},
		"no services":        {[]string{planProto, `syntax = "proto3"; option go_package = "none"; message None {}`}, planPlugin, both[:1]},
		"no implementation":  {[]string{planProto}, "package main\n\nfunc main() {}\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			useDirectory(t, dir)
			buildPlugin(t, "plugin", tt.plugin)
			names := make([]string, 0, len(tt.protos))
			for i, proto := range tt.protos {
				names = append(names, fmt.Sprintf("file%d.proto", i))
				write(t, names[i], proto)
			}
			write(t, options.ConfigFilename, `modules:
  - name: app
    destination: out
    mod: example.com/app
    go: 1.27.0
    protos: [`+strings.Join(names, ", ")+`]
    dependencies: [`+strings.ReplaceAll(strings.TrimSpace(planRequires), "\n", ", ")+`]
    plugins: [plugin/plans.so]
`)
			if err := (&options.ModuleBuild{}).Run(); err != nil {
				t.Fatal(err)
			}

			address, admin := freeAddress(t), freeAddress(t)
			t.Setenv("HTTP_ADDR", address)
			t.Setenv("ADMIN_ADDR", admin)
			var log strings.Builder
			program := exec.Command(filepath.Join(dir, "out", "app"))
			program.Stdout, program.Stderr = &log, &log
			if err := program.Start(); err != nil {
				t.Fatal(err)
			}
			if tt.paths == nil {
				if err := program.Wait(); err == nil || !strings.Contains(log.String(), "cannot resolve") {
					t.Errorf("got %v, %s", err, log.String())
				}
				return
			}
			defer func() {
				_ = program.Process.Signal(os.Interrupt)
				if err := program.Wait(); err != nil {
					t.Errorf("stop: %v, %s", err, log.String())
				}
			}()
			for _, path := range tt.paths {
				if got := request(t, "http://"+address+path); got != "200 {\"id\":\"1\",\"name\":\"Basic\"}" {
					t.Errorf("%s: got %s", path, got)
				}
			}
			if got := request(t, "http://"+admin+"/readyz"); !strings.HasPrefix(got, "200") {
				t.Errorf("ready: got %s", got)
			}
		})
	}
}

// freeAddress returns an address that nothing uses.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// request returns the status and the body of an answer. It waits for the server to start.
func request(t *testing.T, url string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		method, body := http.MethodPost, `{"id":"1"}`
		if strings.HasSuffix(url, "/readyz") {
			method, body = http.MethodGet, ""
		}
		in, err := http.NewRequest(method, url, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		in.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(in)
		if err != nil {
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			continue
		}
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(res.StatusCode, " ", string(out))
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
