package options

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/google/uuid"
	flaggy "github.com/vedadiyan/flaggy/pkg"
	"github.com/vedadiyan/protov/internal/compiler"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
)

const (
	// ConfigFilename is the name of the file with the configuration of the
	// modules.
	ConfigFilename = "mod.yml"
	// DockerfileTemplate is the Dockerfile for a module that was built, without the
	// name of the base image.
	DockerfileTemplate = `
FROM %s
COPY . /srv
RUN chmod 755 /srv/app
WORKDIR /srv
CMD ./app
`
	// DefaultImage is the base image of modules without plugins.
	DefaultImage = "alpine:latest"
	// PluginImage is the base image of modules with plugins. They need the C library
	// of GNU, which Alpine does not have.
	PluginImage = "debian:stable-slim"
)

var (
	// ErrConfigExists is returned if the configuration would be overwritten.
	ErrConfigExists = errors.New("module configuration already exists")
	// ErrConfigNotFound is returned if there is no configuration.
	ErrConfigNotFound = errors.New("module configuration not found")
	// ErrInvalidConfig is returned if the configuration is incomplete.
	ErrInvalidConfig = errors.New("invalid configuration")
	// ErrInvalidDependency is returned if a dependency is not a path and a
	// version.
	ErrInvalidDependency = errors.New("invalid dependency format")
	// ErrInvalidReplace is returned if a replacement is not two dependencies with
	// an arrow.
	ErrInvalidReplace = errors.New("invalid replace format")
	// ErrInvalidPlugin is returned if a plugin cannot be used.
	ErrInvalidPlugin = errors.New("invalid plugin")
	// ErrBuildFailed is returned if Go could not build a module.
	ErrBuildFailed = errors.New("build failed")
	// ErrNoTag is returned if the image has no tag.
	ErrNoTag = errors.New("tag is required")
	// ErrProtoVHomeNotSet is returned if the directory of protov is not known.
	ErrProtoVHomeNotSet = errors.New("protov environment variable not set")
)

type (
	// ModuleConfig is the configuration of a module.
	ModuleConfig struct {
		// Name is the name of the module.
		Name string `yaml:"name"`
		// Destination is the output directory. Its content is replaced by the binary
		// after a build.
		Destination string `yaml:"destination"`
		// Mod is the path of the Go module.
		Mod string `yaml:"mod"`
		// GoVersion is the Go version of the Go module.
		GoVersion string `yaml:"go"`
		// ProtoFiles lists the protobuf files to compile.
		ProtoFiles []string `yaml:"protos"`
		// Dependencies lists required Go modules, each as a path and a version.
		Dependencies []string `yaml:"dependencies"`
		// Replacements lists replaced Go modules, each as "old => new".
		Replacements []string `yaml:"replacements"`
		// MainTemplate lists the templates for the main package. A module with plugins
		// does not need any: its program is then generated.
		MainTemplate []string `yaml:"mainTemplate"`
		// BuildFlags lists further arguments for go build.
		BuildFlags []string `yaml:"buildFlags"`
		// Environment holds environment variables for the build.
		Environment map[string]string `yaml:"environment"`
		// Plugins lists the shared objects with the implementations of the services.
		// They are copied to the directory lib next to the binary. The main program opens
		// them, and their init functions put the services into the vedio container. Then it
		// registers the handlers and starts the server.
		Plugins []string `yaml:"plugins,omitempty"`
		// Tests lists tests. It is not used yet.
		Tests []string `yaml:"tests"`
	}
	// Config is the content of the configuration file.
	Config struct {
		// Modules lists the modules.
		Modules []ModuleConfig `yaml:"modules"`
	}
	// Module is the command that creates and builds modules.
	Module struct {
		// Init creates a configuration file.
		Init ModuleInit `long:"init" help:"initializes a new module"`
		// Build builds the modules.
		Build ModuleBuild `long:"build" help:"builds the module into a standalone Go application"`
		// Dockerize builds images of the modules.
		Dockerize ModuleDockerize `long:"dockerize" help:"containerizes the module"`
		// Help shows the help.
		Help bool `long:"help" help:"shows help"`
	}
	// ModuleInit is the command that creates a configuration file.
	ModuleInit struct {
	}
	// ModuleBuild is the command that builds the modules.
	ModuleBuild struct {
		// Source leaves the generated source code and does not build a binary.
		Source bool `long:"--source" help:"builds the module into Go source code"`
		// Help shows the help.
		Help bool `long:"help" help:"shows help"`
	}
	// ModuleDockerize is the command that builds images of the modules.
	ModuleDockerize struct {
		// Tag is the tag of the image.
		Tag string `long:"--tag" help:"image tag name"`
		// Builder is the tool that builds the image. The default is docker.
		Builder *string `long:"--builder" help:"specifies which tool to use to build the image"`
		// Platform is the platform of the image.
		Platform *string `long:"--platform" help:"specifies the platform for which the image must be built"`
		// Buildx uses buildx.
		Buildx bool `long:"--buildx" help:"use buildx to build the image"`
		// Help shows the help.
		Help bool `long:"help" help:"shows help"`
	}
)

// Run prints the help, because no command was given.
func (mod *Module) Run() error {
	flaggy.PrintHelp()
	return nil
}

// Validate returns an error if there are no modules or one of them is
// incomplete.
func (c *Config) Validate() error {
	if len(c.Modules) == 0 {
		return fmt.Errorf("%w: no modules defined", ErrInvalidConfig)
	}

	for i, module := range c.Modules {
		if err := module.Validate(); err != nil {
			return fmt.Errorf("module at index %d: %w", i, err)
		}
	}

	return nil
}

// Validate returns an error if a required value is missing, or a dependency or
// a replacement is invalid.
func (mc *ModuleConfig) Validate() error {
	if mc.Name == "" {
		return fmt.Errorf("%w: name is required", ErrInvalidConfig)
	}
	if mc.Destination == "" {
		return fmt.Errorf("%w: destination is required", ErrInvalidConfig)
	}
	if mc.Mod == "" {
		return fmt.Errorf("%w: mod is required", ErrInvalidConfig)
	}
	if mc.GoVersion == "" {
		return fmt.Errorf("%w: go version is required", ErrInvalidConfig)
	}

	for _, dep := range mc.Dependencies {
		if _, err := ParseDependency(dep); err != nil {
			return fmt.Errorf("invalid dependency %q: %w", dep, err)
		}
	}

	for _, repl := range mc.Replacements {
		if err := validateReplacement(repl); err != nil {
			return fmt.Errorf("invalid replacement %q: %w", repl, err)
		}
	}

	return mc.validatePlugins()
}

// Run writes a default configuration, unless there already is one.
func (mi *ModuleInit) Run() error {
	if _, err := os.Stat(ConfigFilename); err == nil {
		return ErrConfigExists
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to check config file: %w", err)
	}

	config := mi.createDefaultConfig()

	if err := config.Validate(); err != nil {
		return fmt.Errorf("generated invalid config: %w", err)
	}

	data, err := yaml.Marshal(config)
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	if err := WriteFile(ConfigFilename, data, 0644); err != nil {
		return fmt.Errorf("failed to write config: %w", err)
	}

	return nil
}

// createDefaultConfig returns a configuration with one module for the current
// system.
func (mi *ModuleInit) createDefaultConfig() *Config {
	return &Config{
		Modules: []ModuleConfig{
			{
				Name:        "app",
				Destination: "./out/app",
				Mod:         "org/com/app",
				GoVersion:   strings.TrimPrefix(runtime.Version(), "go"),
				Dependencies: []string{
					"github.com/vedadiyan/protolizer v1.3.0",
				},
				Environment: map[string]string{
					"GOOS":   runtime.GOOS,
					"GOARCH": runtime.GOARCH,
				},
			},
		},
	}
}

// Run builds the modules of the configuration.
func (mb *ModuleBuild) Run() error {
	if mb.Help {
		flaggy.PrintHelp()
		return nil
	}

	config, err := mb.loadConfig()
	if err != nil {
		return err
	}

	if err := config.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	return Build(config, mb.Source)
}

// loadConfig reads the configuration.
func (mb *ModuleBuild) loadConfig() (*Config, error) {
	data, err := ReadFile(ConfigFilename)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrConfigNotFound
		}
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}

	return &config, nil
}

// Run builds the images of the modules.
func (md *ModuleDockerize) Run() error {
	if md.Help {
		flaggy.PrintHelp()
		return nil
	}

	if len(md.Tag) == 0 {
		flaggy.PrintHelp()
		return ErrNoTag
	}

	if strings.ContainsAny(md.Tag, " \t\n\r") {
		return fmt.Errorf("invalid tag: contains whitespace")
	}

	config, err := md.loadConfig()
	if err != nil {
		return err
	}

	if err := config.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	if err := Build(config, false); err != nil {
		return fmt.Errorf("build failed: %w", err)
	}

	return md.dockerizeModules(config)
}

// loadConfig reads the configuration.
func (md *ModuleDockerize) loadConfig() (*Config, error) {
	data, err := ReadFile(ConfigFilename)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrConfigNotFound
		}
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}

	return &config, nil
}

// dockerizeModules builds an image of every module.
func (md *ModuleDockerize) dockerizeModules(config *Config) error {
	builder := md.getBuilder()
	buildxFlag := md.getBuildxFlag()
	platform := md.getPlatform()

	for _, module := range config.Modules {
		if err := md.dockerizeModule(module, builder, buildxFlag, platform); err != nil {
			return fmt.Errorf("failed to dockerize module %q: %w", module.Name, err)
		}
	}

	return nil
}

// dockerizeModule builds a module and an image of it, and removes the output
// directory.
func (md *ModuleDockerize) dockerizeModule(module ModuleConfig, builder, buildxFlag, platform string) error {
	dockerfilePath := filepath.Join(module.Destination, "Dockerfile")
	image := DefaultImage
	if len(module.Plugins) != 0 {
		image = PluginImage
	}
	if err := WriteFile(dockerfilePath, fmt.Appendf(nil, DockerfileTemplate, image), 0644); err != nil {
		return fmt.Errorf("failed to write Dockerfile: %w", err)
	}

	args := md.buildDockerArgs(buildxFlag, platform)
	if err := Exec(builder, module.Destination, args...); err != nil {
		return fmt.Errorf("docker build failed: %w", err)
	}

	if err := os.RemoveAll(module.Destination); err != nil {
		return fmt.Errorf("failed to cleanup: %w", err)
	}

	return nil
}

// getBuilder returns the tool that builds the image.
func (md *ModuleDockerize) getBuilder() string {
	if md.Builder != nil && *md.Builder != "" {
		return *md.Builder
	}
	return "docker"
}

// getBuildxFlag returns the argument for buildx, or an empty string.
func (md *ModuleDockerize) getBuildxFlag() string {
	if md.Buildx {
		return "buildx"
	}
	return ""
}

// getPlatform returns the argument for the platform, or an empty string.
func (md *ModuleDockerize) getPlatform() string {
	if md.Platform != nil && *md.Platform != "" {
		return "--platform=" + *md.Platform
	}
	return ""
}

// buildDockerArgs returns the arguments for the tool that builds the image.
func (md *ModuleDockerize) buildDockerArgs(buildxFlag, platform string) []string {
	args := []string{"build"}

	if buildxFlag != "" {
		args = append(args, buildxFlag)
	}

	if platform != "" {
		args = append(args, platform)
	}

	args = append(args, "-t", md.Tag, ".")

	if md.Buildx {
		args = append(args, "--output", "type=docker")
	}

	return args
}

// Build generates the code of every module and, unless sourceOnly is set,
// builds the binaries.
func Build(config *Config, sourceOnly bool) error {
	if config == nil {
		return fmt.Errorf("%w: config is nil", ErrInvalidConfig)
	}

	for _, module := range config.Modules {
		if err := buildModule(module, sourceOnly); err != nil {
			return fmt.Errorf("failed to build module %q: %w", module.Name, err)
		}
	}

	return nil
}

// buildModule generates the code of a module, including the packages that its
// files import, and builds the binary.
func buildModule(module ModuleConfig, sourceOnly bool) error {
	if err := EnsureDirectory(module.Destination, 0755); err != nil {
		return err
	}

	if err := createGoMod(module); err != nil {
		return fmt.Errorf("failed to create go.mod: %w", err)
	}

	files, err := compileProtoFiles(module)
	if err != nil {
		return fmt.Errorf("proto compilation failed: %w", err)
	}

	if err := generateMainFiles(module, files); err != nil {
		return fmt.Errorf("main generation failed: %w", err)
	}

	globalMap := make([]*compiler.File, 0)
	loaded := make(map[string]bool)

	var recursiveLoad func(map[string]*compiler.File)
	recursiveLoad = func(externals map[string]*compiler.File) {
		for key, value := range externals {
			if loaded[key] {
				continue
			}
			loaded[key] = true
			globalMap = append(globalMap, value)
			recursiveLoad(value.Externals)
		}
	}

	for _, file := range files {
		recursiveLoad(file.Externals)
	}

	for _, file := range globalMap {
		if strings.HasPrefix(file.FilePath, module.Mod) {
			continue
		}
		if err := compileAndWriteFile(file, module.Mod, fmt.Sprintf("%s/autogen", module.Destination), func(file *compiler.File) {
			for key, value := range file.Imports {
				if !strings.HasPrefix(key, module.Mod) {
					delete(file.Imports, key)
					file.Imports[fmt.Sprintf("%s/autogen/%s", module.Mod, key)] = value
				}
			}
		}); err != nil {
			return fmt.Errorf("compilation error for %q: %w", file.FileName, err)
		}
	}

	if sourceOnly {
		return copyExistingPlugins(module)
	}
	if err := buildBinary(module); err != nil {
		return fmt.Errorf("binary build failed: %w", err)
	}

	return nil
}

// createGoMod writes the go.mod file of a module.
func createGoMod(module ModuleConfig) error {
	mod := new(modfile.File)

	if err := mod.AddModuleStmt(module.Mod); err != nil {
		return fmt.Errorf("failed to add module statement: %w", err)
	}

	if err := mod.AddGoStmt(module.GoVersion); err != nil {
		return fmt.Errorf("failed to add go version: %w", err)
	}

	for _, dep := range module.Dependencies {
		if err := addDependency(mod, dep); err != nil {
			return err
		}
	}

	for _, repl := range module.Replacements {
		if err := addReplacement(mod, repl); err != nil {
			return err
		}
	}

	modBytes, err := mod.Format()
	if err != nil {
		return fmt.Errorf("failed to format go.mod: %w", err)
	}

	modPath := filepath.Join(module.Destination, "go.mod")
	return WriteFile(modPath, modBytes, 0644)
}

// addDependency adds a required module to a go.mod file.
func addDependency(mod *modfile.File, dep string) error {
	parts, err := ParseDependency(dep)
	if err != nil {
		return err
	}

	if err := mod.AddRequire(parts[0], parts[1]); err != nil {
		return fmt.Errorf("failed to add dependency %q: %w", dep, err)
	}

	return nil
}

// addReplacement adds a replaced module to a go.mod file.
func addReplacement(mod *modfile.File, repl string) error {
	segments := strings.Split(repl, "=>")
	if len(segments) != 2 {
		return fmt.Errorf("%w: expected format 'old => new', got %q", ErrInvalidReplace, repl)
	}

	oldDep, err := ParseDependency(strings.TrimSpace(segments[0]))
	if err != nil {
		return fmt.Errorf("%w in old dependency: %v", ErrInvalidReplace, err)
	}

	newDep, err := ParseDependency(strings.TrimSpace(segments[1]))
	if err != nil {
		return fmt.Errorf("%w in new dependency: %v", ErrInvalidReplace, err)
	}

	if err := mod.AddReplace(oldDep[0], oldDep[1], newDep[0], newDep[1]); err != nil {
		return fmt.Errorf("failed to add replacement: %w", err)
	}

	return nil
}

// compileProtoFiles compiles the protobuf files of a module. Imported packages
// that are not in the module are expected in its autogen directory.
func compileProtoFiles(module ModuleConfig) ([]*compiler.File, error) {
	if len(module.ProtoFiles) == 0 {
		return []*compiler.File{}, nil
	}

	var allFiles []*compiler.File

	for _, protoPath := range module.ProtoFiles {
		if err := ValidateProtoFile(protoPath); err != nil {
			return nil, fmt.Errorf("invalid proto file %q: %w", protoPath, err)
		}

		ast, err := CompileFile(protoPath, module.Mod, module.Destination, func(file *compiler.File) {
			// The main program registers the handlers after it has loaded the plugins.
			for _, service := range file.Services {
				service.Explicit = service.Explicit || len(module.Plugins) != 0
			}
			for key, value := range file.Imports {
				if !strings.HasPrefix(key, module.Mod) {
					delete(file.Imports, key)
					file.Imports[fmt.Sprintf("%s/autogen/%s", module.Mod, key)] = value
				}
			}
		})
		if err != nil {
			return nil, fmt.Errorf("failed to compile %q: %w", protoPath, err)
		}

		if err := processCodeGeneration(ast, module.Destination); err != nil {
			return nil, err
		}

		allFiles = append(allFiles, ast.Files...)
	}

	return allFiles, nil
}

// processCodeGeneration runs the templates that the services of the files ask
// for.
func processCodeGeneration(ast *compiler.AST, destination string) error {
	for _, file := range ast.Files {
		outputDir := filepath.Join(destination, file.FilePath)
		if err := ProcessServiceCodeGeneration(file, ast, outputDir); err != nil {
			return fmt.Errorf("code generation failed: %w", err)
		}
	}
	return nil
}

// generateMainFiles runs the templates for the main package of a module.
func generateMainFiles(module ModuleConfig, files []*compiler.File) error {
	if len(module.MainTemplate) == 0 && len(module.Plugins) == 0 {
		return nil
	}

	cmdDir := filepath.Join(module.Destination, "cmd")
	if err := EnsureDirectory(cmdDir, 0755); err != nil {
		return err
	}

	if len(module.MainTemplate) == 0 {
		return generatePluginMain(module, files)
	}

	for _, templatePath := range module.MainTemplate {
		baseName := filepath.Base(templatePath)
		outputName := strings.TrimSuffix(baseName, filepath.Ext(baseName))

		if err := ProcessTemplate(templatePath, files, cmdDir, outputName); err != nil {
			return fmt.Errorf("failed to process main template %q: %w", templatePath, err)
		}
	}

	return nil
}

// buildBinary builds the binary of a module. It replaces the generated code.
func buildBinary(module ModuleConfig) error {
	tmpDir := os.TempDir()
	tmpBinary := filepath.Join(tmpDir, uuid.New().String())

	// The output directory is emptied later, and the plugins can be in it.
	plugins, err := readPlugins(module)
	if err != nil {
		return err
	}

	buildArgs := []string{"build", "-o", tmpBinary}
	if len(module.Plugins) != 0 {
		buildArgs = append(buildArgs, pluginBuildFlags...)
		if err := setEnvironment(pluginEnvironment); err != nil {
			return err
		}
	}
	buildArgs = append(buildArgs, module.BuildFlags...)
	buildArgs = append(buildArgs, "./cmd/")

	if err := setEnvironment(module.Environment); err != nil {
		return err
	}

	if err := Exec("go", module.Destination, "mod", "tidy"); err != nil {
		return fmt.Errorf("%w: %v", ErrBuildFailed, err)
	}

	if err := Exec("go", module.Destination, buildArgs...); err != nil {
		return fmt.Errorf("%w: %v", ErrBuildFailed, err)
	}

	if err := cleanupAndMoveBinary(module, tmpBinary); err != nil {
		return err
	}

	return writePlugins(module, plugins)
}

// setEnvironment sets environment variables of this process, which the build
// inherits.
func setEnvironment(env map[string]string) error {
	for key, value := range env {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("failed to set environment variable %s: %w", key, err)
		}
	}
	return nil
}

// cleanupAndMoveBinary removes everything in the output directory and moves the
// binary there.
func cleanupAndMoveBinary(module ModuleConfig, tmpBinary string) error {
	entries, err := os.ReadDir(module.Destination)
	if err != nil {
		return fmt.Errorf("failed to read destination directory: %w", err)
	}

	for _, entry := range entries {
		path := filepath.Join(module.Destination, entry.Name())
		if err := os.RemoveAll(path); err != nil {
			return fmt.Errorf("failed to remove %q: %w", path, err)
		}
	}

	binaryName := getBinaryName(module.Environment["GOOS"])
	finalPath := filepath.Join(module.Destination, binaryName)

	if err := os.Rename(tmpBinary, finalPath); err != nil {
		return fmt.Errorf("failed to move binary: %w", err)
	}

	if err := os.Chmod(finalPath, 0755); err != nil {
		return fmt.Errorf("failed to set executable permissions: %w", err)
	}

	return nil
}

// getBinaryName returns the file name of the binary for an operating system.
func getBinaryName(goos string) string {
	switch goos {
	case "windows":
		return "app.exe"
	case "darwin":
		return "app.dmg"
	default:
		return "app"
	}
}

// ParseDependency splits a dependency into a path and a version. The version is
// v0.0.0 if there is none.
func ParseDependency(dep string) ([2]string, error) {
	dep = strings.TrimSpace(dep)
	if dep == "" {
		return [2]string{}, fmt.Errorf("%w: empty dependency", ErrInvalidDependency)
	}

	segments := strings.Fields(dep)
	if len(segments) > 2 {
		return [2]string{}, fmt.Errorf("%w: expected 'path' or 'path version', got %q", ErrInvalidDependency, dep)
	}

	path := segments[0]
	version := "v0.0.0"

	if len(segments) == 2 {
		version = segments[1]
		if !strings.HasPrefix(version, "v") && version != "latest" {
			return [2]string{}, fmt.Errorf("%w: version must start with 'v' or be 'latest', got %q", ErrInvalidDependency, version)
		}
	}

	return [2]string{path, version}, nil
}

// validateReplacement returns an error if a replacement is invalid.
func validateReplacement(repl string) error {
	segments := strings.Split(repl, "=>")
	if len(segments) != 2 {
		return fmt.Errorf("%w: expected format 'old => new'", ErrInvalidReplace)
	}

	if _, err := ParseDependency(strings.TrimSpace(segments[0])); err != nil {
		return fmt.Errorf("%w: invalid old dependency", ErrInvalidReplace)
	}

	if _, err := ParseDependency(strings.TrimSpace(segments[1])); err != nil {
		return fmt.Errorf("%w: invalid new dependency", ErrInvalidReplace)
	}

	return nil
}

// ParseGoFile parses Go code.
func ParseGoFile(code []byte) (string, error) {
	if len(code) == 0 {
		return "", errors.New("empty Go source code")
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "temp.go", code, parser.PackageClauseOnly)
	if err != nil {
		return "", fmt.Errorf("failed to parse Go file: %w", err)
	}

	if file.Name == nil {
		return "", errors.New("package name not found")
	}

	return file.Name.Name, nil
}
