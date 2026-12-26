package options_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/vedadiyan/protov/cmd/options"
	"github.com/vedadiyan/protov/internal/compiler"
)

// useHome sets the home directory, which contains the directory of protov, for
// the time of a test.
func useHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return home
}

// useDirectory sets the working directory for the time of a test.
func useDirectory(t *testing.T, dir string) {
	t.Helper()
	current, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(current) })
}

// need skips a test if a tool is not installed.
func need(t *testing.T, tools ...string) {
	t.Helper()
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
}

func write(t *testing.T, file string, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestValidatePaths(t *testing.T) {
	dir := t.TempDir()
	file := write(t, filepath.Join(dir, "a.proto"), "x")
	long := strings.Repeat("a", options.MaxPathLength+1)

	tests := []struct {
		name string
		err  error
		want error
	}{
		{"empty path", options.ValidateFilePath(""), options.ErrInvalidPath},
		{"long path", options.ValidateFilePath(long), options.ErrInvalidPath},
		{"null byte", options.ValidateFilePath("a\x00b"), options.ErrInvalidPath},
		{"valid path", options.ValidateFilePath(file), nil},
		{"missing file", options.ValidateFileExists(filepath.Join(dir, "missing")), options.ErrFileNotFound},
		{"directory", options.ValidateFileExists(dir), options.ErrInvalidPath},
		{"no path", options.ValidateFileExists(""), options.ErrInvalidPath},
		{"protobuf file", options.ValidateProtoFile(file), nil},
		{"other file", options.ValidateProtoFile(write(t, filepath.Join(dir, "a.txt"), "x")), options.ErrInvalidExtension},
		{"empty output", options.ValidateOutputPath(""), options.ErrInvalidPath},
		{"long output", options.ValidateOutputPath(long), options.ErrInvalidPath},
		{"output with null byte", options.ValidateOutputPath("a\x00b"), options.ErrInvalidPath},
		{"output is a file", options.ValidateOutputPath(file), options.ErrInvalidPath},
		{"output", options.ValidateOutputPath(dir), nil},
		{"new output", options.ValidateOutputPath(filepath.Join(dir, "new")), nil},
	}
	for _, tt := range tests {
		if !errors.Is(tt.err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, tt.err, tt.want)
		}
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	if err := options.WriteFile(file, nil, 0644); !errors.Is(err, options.ErrEmptyData) {
		t.Errorf("empty file: %v", err)
	}
	if err := options.WriteFile("", []byte("x"), 0644); !errors.Is(err, options.ErrInvalidPath) {
		t.Errorf("no path: %v", err)
	}
	if err := options.WriteFile(filepath.Join(dir, "missing", "a"), []byte("x"), 0644); err == nil {
		t.Error("missing directory: expected an error")
	}
	if err := options.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if data, err := options.ReadFile(file); err != nil || string(data) != "x" {
		t.Errorf("got %q, %v", data, err)
	}
	if _, err := options.ReadFile(filepath.Join(dir, "missing")); !errors.Is(err, options.ErrFileNotFound) {
		t.Errorf("missing file: %v", err)
	}
	if _, err := options.ReadFile(""); !errors.Is(err, options.ErrInvalidPath) {
		t.Errorf("no path: %v", err)
	}
	if err := options.EnsureDirectory("", 0755); !errors.Is(err, options.ErrInvalidPath) {
		t.Errorf("no directory: %v", err)
	}
	if err := options.EnsureDirectory(filepath.Join(file, "sub"), 0755); err == nil {
		t.Error("directory in a file: expected an error")
	}
	if got := options.SanitizeFilename(" ../a/b\\c\x00.go "); got != "abc.go" {
		t.Errorf("SanitizeFilename() = %q", got)
	}
	if got := options.SanitizeFilename(strings.Repeat("a", 300)); len(got) != options.MaxFilenameLength {
		t.Errorf("SanitizeFilename() returned %d characters", len(got))
	}
}

func TestTools(t *testing.T) {
	if err := options.CheckTools([]string{"go", "missing-tool"}); !errors.Is(err, options.ErrToolNotFound) {
		t.Errorf("CheckTools() = %v", err)
	}
	if err := options.Exec("go", t.TempDir(), "no-such-command"); err == nil || !strings.Contains(err.Error(), "no-such-command") {
		t.Errorf("Exec() = %v", err)
	}
	need(t, "goimports")
	if err := options.Format(t.TempDir(), "missing.go"); err == nil {
		t.Error("Format(): expected an error")
	}
	t.Setenv("PATH", "")
	if err := options.Format(t.TempDir(), "missing.go"); !errors.Is(err, options.ErrToolNotFound) {
		t.Errorf("Format() without tools = %v", err)
	}
}

func TestProcessTemplate(t *testing.T) {
	need(t, "goimports")
	home, out := useHome(t), t.TempDir()
	templates := filepath.Join(home, "protov", "templates")
	write(t, filepath.Join(templates, "svc.go.tmpl"), "package {{.PackageName}}\nconst Name = \"{{.Service.Name}}\"\n")
	write(t, filepath.Join(templates, "text.txt.tmpl"), "{{.Service.Name}}")
	empty := write(t, filepath.Join(templates, "empty.tmpl"), "")
	invalid := write(t, filepath.Join(templates, "invalid.tmpl"), "{{")
	failing := write(t, filepath.Join(templates, "failing.tmpl"), "{{.Missing}}")
	nothing := write(t, filepath.Join(templates, "nothing.tmpl"), "{{if false}}x{{end}}")
	broken := write(t, filepath.Join(templates, "broken.go.tmpl"), "package")

	file := &compiler.File{PackageName: "users", Services: []*compiler.Service{
		{Name: "Users", CodeGeneration: []string{"svc.go.tmpl", "text.txt.tmpl"}},
	}}
	if err := options.ProcessServiceCodeGeneration(file, nil, out); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(filepath.Join(out, "users.svc.go"))
	if err != nil || !strings.Contains(string(code), `const Name = "Users"`) {
		t.Errorf("got %q, %v", code, err)
	}
	if text, err := os.ReadFile(filepath.Join(out, "users.text.txt")); err != nil || string(text) != "Users" {
		t.Errorf("got %q, %v", text, err)
	}

	file.Services[0].CodeGeneration = []string{"missing.tmpl"}
	if err := options.ProcessServiceCodeGeneration(file, nil, out); !errors.Is(err, options.ErrFileNotFound) {
		t.Errorf("missing template: %v", err)
	}
	for _, template := range []string{empty, invalid, failing, nothing} {
		if err := options.ProcessTemplate(template, struct{}{}, out, "a.txt"); err == nil {
			t.Errorf("%s: expected an error", filepath.Base(template))
		}
	}
	if err := options.ProcessTemplate(broken, nil, out, "broken.go"); err == nil {
		t.Error("invalid Go code: expected an error")
	}
	if err := options.ProcessTemplate(broken, nil, out, "/"); !errors.Is(err, options.ErrInvalidFilename) {
		t.Errorf("no file name: %v", err)
	}
}

func TestConfigValidation(t *testing.T) {
	valid := options.ModuleConfig{Name: "a", Destination: "out", Mod: "example.com/a", GoVersion: "1.23.0"}
	change := func(fn func(*options.ModuleConfig)) options.ModuleConfig {
		out := valid
		fn(&out)
		return out
	}
	if err := (&options.Config{Modules: []options.ModuleConfig{valid}}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (&options.Config{}).Validate(); !errors.Is(err, options.ErrInvalidConfig) {
		t.Errorf("no modules: %v", err)
	}
	for name, tt := range map[string]struct {
		module options.ModuleConfig
		want   error
	}{
		"name":        {change(func(m *options.ModuleConfig) { m.Name = "" }), options.ErrInvalidConfig},
		"destination": {change(func(m *options.ModuleConfig) { m.Destination = "" }), options.ErrInvalidConfig},
		"mod":         {change(func(m *options.ModuleConfig) { m.Mod = "" }), options.ErrInvalidConfig},
		"go":          {change(func(m *options.ModuleConfig) { m.GoVersion = "" }), options.ErrInvalidConfig},
		"dependency":  {change(func(m *options.ModuleConfig) { m.Dependencies = []string{"a b c"} }), options.ErrInvalidDependency},
		"no arrow":    {change(func(m *options.ModuleConfig) { m.Replacements = []string{"a"} }), options.ErrInvalidReplace},
		"old":         {change(func(m *options.ModuleConfig) { m.Replacements = []string{" => b"} }), options.ErrInvalidReplace},
		"new":         {change(func(m *options.ModuleConfig) { m.Replacements = []string{"a => "} }), options.ErrInvalidReplace},
	} {
		if err := (&options.Config{Modules: []options.ModuleConfig{tt.module}}).Validate(); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}

	for in, want := range map[string][2]string{"a": {"a", "v0.0.0"}, " a  v1.2.3 ": {"a", "v1.2.3"}, "a latest": {"a", "latest"}} {
		if got, err := options.ParseDependency(in); err != nil || got != want {
			t.Errorf("ParseDependency(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "a 1.0", "a v1 b"} {
		if _, err := options.ParseDependency(in); !errors.Is(err, options.ErrInvalidDependency) {
			t.Errorf("ParseDependency(%q) = %v", in, err)
		}
	}
	if name, err := options.ParseGoFile([]byte("package a")); err != nil || name != "a" {
		t.Errorf("ParseGoFile() = %q, %v", name, err)
	}
	for _, code := range []string{"", "func"} {
		if _, err := options.ParseGoFile([]byte(code)); err == nil {
			t.Errorf("ParseGoFile(%q): expected an error", code)
		}
	}
}

func TestModuleInit(t *testing.T) {
	useDirectory(t, t.TempDir())
	if err := (&options.ModuleBuild{}).Run(); err == nil {
		t.Error("build without a configuration: expected an error")
	}
	if err := (&options.ModuleDockerize{Tag: "a"}).Run(); err == nil {
		t.Error("dockerize without a configuration: expected an error")
	}
	if err := (&options.ModuleInit{}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := (&options.ModuleInit{}).Run(); !errors.Is(err, options.ErrConfigExists) {
		t.Errorf("second configuration: %v", err)
	}
	if err := (&options.ModuleBuild{Source: true}).Run(); err != nil {
		t.Errorf("build: %v", err)
	}
	if code, err := os.ReadFile(filepath.Join("out", "app", "go.mod")); err != nil || !strings.Contains(string(code), "github.com/vedadiyan/protolizer v1") {
		t.Errorf("go.mod: %q, %v", code, err)
	}

	for _, content := range []string{"modules: 1", "modules: []"} {
		write(t, options.ConfigFilename, content)
		if err := (&options.ModuleBuild{}).Run(); err == nil {
			t.Errorf("build with %q: expected an error", content)
		}
		if err := (&options.ModuleDockerize{Tag: "a"}).Run(); err == nil {
			t.Errorf("dockerize with %q: expected an error", content)
		}
	}
}

// The builder of images is replaced by a script that stores its arguments.
func TestModuleBuildAndDockerize(t *testing.T) {
	need(t, "goimports", "go")
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	t.Setenv("GOWORK", "off")
	dir := t.TempDir()
	useDirectory(t, dir)
	template := write(t, filepath.Join(dir, "main.go.tmpl"), "package main\n\nfunc main() {\n{{range .}} println(\"{{.PackageName}}\")\n{{end}}}\n")
	write(t, "mod.yml", `modules:
  - name: app
    destination: out
    mod: example.com/app
    go: 1.23.0
    mainTemplate: [`+template+`]
    environment: {GOOS: `+runtime.GOOS+`}
`)
	if err := (&options.ModuleBuild{}).Run(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("out")
	if err != nil || len(entries) != 1 {
		t.Fatalf("got %v, %v, want only the binary", entries, err)
	}

	arguments := filepath.Join(dir, "arguments")
	builder := write(t, filepath.Join(dir, "builder.sh"), "#!/bin/sh\necho \"$@\" > "+arguments+"\ntest -f Dockerfile\n")
	if err := os.Chmod(builder, 0755); err != nil {
		t.Fatal(err)
	}
	platform := "linux/amd64"
	if err := (&options.ModuleDockerize{Tag: "app:1", Builder: &builder, Platform: &platform, Buildx: true}).Run(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(arguments)
	if want := "build buildx --platform=linux/amd64 -t app:1 . --output type=docker"; err != nil || strings.TrimSpace(string(got)) != want {
		t.Errorf("arguments = %q, %v, want %q", got, err, want)
	}
	if _, err := os.Stat("out"); !os.IsNotExist(err) {
		t.Errorf("output directory was not removed: %v", err)
	}

	missing := "missing-builder"
	if err := (&options.ModuleDockerize{Tag: "app:1", Builder: &missing}).Run(); err == nil {
		t.Error("missing builder: expected an error")
	}
	for tag, want := range map[string]error{"": options.ErrNoTag, "a b": nil} {
		if err := (&options.ModuleDockerize{Tag: tag}).Run(); err == nil || want != nil && !errors.Is(err, want) {
			t.Errorf("tag %q: %v", tag, err)
		}
	}
}

func TestBuildErrors(t *testing.T) {
	if err := options.Build(nil, true); !errors.Is(err, options.ErrInvalidConfig) {
		t.Errorf("no configuration: %v", err)
	}
	t.Setenv("GOWORK", "off")
	valid := options.ModuleConfig{Name: "a", Destination: filepath.Join(t.TempDir(), "out"), Mod: "example.com/a", GoVersion: "1.23.0"}
	for name, fn := range map[string]func(*options.ModuleConfig){
		"destination": func(m *options.ModuleConfig) { m.Destination = "" },
		"go version":  func(m *options.ModuleConfig) { m.GoVersion = "x" },
		"dependency":  func(m *options.ModuleConfig) { m.Dependencies = []string{""} },
		"replacement": func(m *options.ModuleConfig) { m.Replacements = []string{"a"} },
		"old":         func(m *options.ModuleConfig) { m.Replacements = []string{" => b"} },
		"new":         func(m *options.ModuleConfig) { m.Replacements = []string{"a => "} },
		"protos":      func(m *options.ModuleConfig) { m.ProtoFiles = []string{"missing.proto"} },
		"template":    func(m *options.ModuleConfig) { m.MainTemplate = []string{"/missing.tmpl"} },
		"no main":     func(*options.ModuleConfig) {},
	} {
		module := valid
		fn(&module)
		if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, false); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}

	module := valid
	module.Dependencies = []string{"example.com/b v1.0.0"}
	module.Replacements = []string{"example.com/b v1.0.0 => example.com/c v1.1.0"}
	if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, true); err != nil {
		t.Fatal(err)
	}
	code, err := os.ReadFile(filepath.Join(module.Destination, "go.mod"))
	if err != nil || !strings.Contains(string(code), "example.com/b v1.0.0 => example.com/c v1.1.0") {
		t.Errorf("go.mod: %q, %v", code, err)
	}
}

func TestPull(t *testing.T) {
	need(t, "git")
	home := useHome(t)
	repository := filepath.Join(t.TempDir(), "shared")
	write(t, filepath.Join(repository, "a.proto"), `syntax = "proto3";`)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "test"},
	} {
		if err := options.Exec("git", repository, args...); err != nil {
			t.Fatal(err)
		}
	}

	if err := (&options.Proto{Repo: repository}).Run(); err != nil {
		t.Fatal(err)
	}
	if err := (&options.Template{Repo: repository}).Run(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"include", "templates"} {
		clone := filepath.Join(home, "protov", name, "shared")
		if err := options.ValidateGitRepository(clone); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := (&options.Proto{Repo: repository}).Run(); !errors.Is(err, options.ErrCloneFailed) {
		t.Errorf("second clone: %v", err)
	}
	if err := (&options.Template{Repo: repository}).Run(); !errors.Is(err, options.ErrCloneFailed) {
		t.Errorf("second clone: %v", err)
	}
	if err := options.ValidateGitRepository(t.TempDir()); err == nil {
		t.Error("expected an error for a directory without a repository")
	}
	noDirectory := t.TempDir()
	write(t, filepath.Join(noDirectory, ".git"), "x")
	if err := options.ValidateGitRepository(noDirectory); err == nil {
		t.Error("expected an error for a file named .git")
	}

	for _, address := range []string{
		"a\x00b", "https://", "http://%zz", "git@host", "git@host:a:b", "ssh://", "ssh://%zz", "file:///a", "../a", "https://a/b;c", " ",
	} {
		if err := (&options.Proto{Repo: address}).Run(); !errors.Is(err, options.ErrInvalidRepo) && address != " " {
			t.Errorf("proto %q: %v", address, err)
		}
		if err := (&options.Template{Repo: address}).Run(); !errors.Is(err, options.ErrInvalidRepo) && address != " " {
			t.Errorf("template %q: %v", address, err)
		}
	}
	for _, run := range []func() error{(&options.Proto{}).Run, (&options.Template{}).Run} {
		if err := run(); !errors.Is(err, options.ErrNoRepo) {
			t.Errorf("no repository: %v", err)
		}
	}

	t.Setenv("PATH", "")
	for _, run := range []func() error{(&options.Proto{Repo: repository}).Run, (&options.Template{Repo: repository}).Run} {
		if err := run(); !errors.Is(err, options.ErrGitNotFound) {
			t.Errorf("without git: %v", err)
		}
	}
}

func TestHelp(t *testing.T) {
	for i, run := range []func() error{
		(&options.Compile{Help: true}).Run, (&options.Module{}).Run, (&options.ModuleBuild{Help: true}).Run,
		(&options.ModuleDockerize{Help: true}).Run, (&options.Pull{}).Run, (&options.Proto{Help: true}).Run,
		(&options.Template{Help: true}).Run,
	} {
		if err := run(); err != nil {
			t.Errorf("command %d: %v", i, err)
		}
	}
	if !slices.Contains(strings.Fields(options.DockerfileTemplate), "FROM") {
		t.Error("Dockerfile has no base image")
	}
}

// blocked returns the path of a file, under which no directory can be created.
func blocked(t *testing.T) string {
	t.Helper()
	return write(t, filepath.Join(t.TempDir(), "file"), "x")
}

func TestCompileFileErrors(t *testing.T) {
	need(t, "goimports")
	dir := t.TempDir()
	file := write(t, filepath.Join(dir, "a.proto"), `syntax = "proto3"; option go_package = "gen/a"; message M { string name = 1; }`)
	keyword := write(t, filepath.Join(dir, "keyword.proto"), `syntax = "proto3"; option go_package = "gen/a"; message func { string name = 1; }`)

	if _, err := options.CompileFile("", "", dir, nil); err == nil {
		t.Error("no file: expected an error")
	}
	if _, err := options.CompileFile(file, "", "", nil); err == nil {
		t.Error("no output: expected an error")
	}
	if _, err := options.CompileFile(keyword, "", dir, nil); err == nil {
		t.Error("invalid Go name: expected an error")
	}
	output := t.TempDir()
	write(t, filepath.Join(output, "gen"), "x")
	if _, err := options.CompileFile(file, "", output, nil); err == nil {
		t.Error("output cannot be created: expected an error")
	}
	if err := (&options.Compile{Files: []string{file}, Output: blocked(t)}).Run(); err == nil {
		t.Error("output is a file: expected an error")
	}

	service := write(t, filepath.Join(dir, "service.proto"), `syntax = "proto3"; option go_package = "gen/b"; message M { string name = 1; }
// @generate missing.tmpl
service S { }`)
	useHome(t)
	if err := (&options.Compile{Files: []string{service}, Output: dir}).Run(); err == nil {
		t.Error("missing template: expected an error")
	}
	module := options.ModuleConfig{Name: "a", Destination: filepath.Join(dir, "out"), Mod: "example.com/a", GoVersion: "1.23.0"}
	for _, proto := range []string{service, keyword} {
		module.ProtoFiles = []string{proto}
		if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, true); err == nil {
			t.Errorf("%s: expected an error", filepath.Base(proto))
		}
	}

	t.Setenv("PATH", "")
	if err := (&options.Compile{Files: []string{file}, Output: dir}).Run(); !errors.Is(err, options.ErrToolNotFound) {
		t.Errorf("without tools: %v", err)
	}
}

func TestBuildDirectories(t *testing.T) {
	t.Setenv("GOWORK", "off")
	module := options.ModuleConfig{Name: "a", Destination: filepath.Join(t.TempDir(), "out"), Mod: "example.com/a", GoVersion: "1.23.0"}
	write(t, filepath.Join(module.Destination, "cmd"), "x")
	module.MainTemplate = []string{"/a.tmpl"}
	if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, true); err == nil {
		t.Error("cmd is a file: expected an error")
	}
	module.MainTemplate = nil
	module.Environment = map[string]string{"": "x"}
	if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, false); err == nil {
		t.Error("invalid environment: expected an error")
	}
	module.Environment = nil
	module.Dependencies = []string{"example.com/missing.invalid v1.0.0"}
	t.Setenv("GOPROXY", "off")
	if err := options.Build(&options.Config{Modules: []options.ModuleConfig{module}}, false); !errors.Is(err, options.ErrBuildFailed) {
		t.Errorf("missing dependency: %v", err)
	}
}

func TestPullDirectories(t *testing.T) {
	need(t, "git")
	run := map[string]func() error{
		"include":   (&options.Proto{Repo: "https://example.com/a"}).Run,
		"templates": (&options.Template{Repo: "https://example.com/a"}).Run,
	}
	for name, fn := range run {
		home := useHome(t)
		write(t, filepath.Join(home, "protov", name), "x")
		if err := fn(); !errors.Is(err, options.ErrDirectoryCreate) {
			t.Errorf("%s is a file: %v", name, err)
		}
		t.Setenv("HOME", blocked(t))
		t.Setenv("USERPROFILE", os.Getenv("HOME"))
		if err := fn(); !errors.Is(err, options.ErrProtoPathNotSet) {
			t.Errorf("no home directory for %s: %v", name, err)
		}
	}
	if err := options.ProcessTemplate("a.tmpl", nil, "", "a"); err == nil {
		t.Error("template without a home directory: expected an error")
	}
}
