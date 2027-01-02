package options

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/vedadiyan/protov/internal/compiler"
)

var (
	// pluginBuildFlags are needed because a program and its plugins must be built
	// in the same way. Without the first, the paths of their source code would have
	// to be the same as well.
	pluginBuildFlags = []string{"-trimpath"}
	// pluginEnvironment is needed because plugins are opened by the C library.
	pluginEnvironment = map[string]string{"CGO_ENABLED": "1"}
)

// validatePlugins returns an error if a plugin has another extension than .so,
// two have the same name, or the system of the module has no plugins.
func (mc *ModuleConfig) validatePlugins() error {
	if len(mc.Plugins) != 0 && cmp.Or(mc.Environment["GOOS"], runtime.GOOS) == "windows" {
		return fmt.Errorf("%w: Go does not support plugins on Windows", ErrInvalidPlugin)
	}

	names := mc.pluginNames()
	for i, name := range names {
		if filepath.Ext(name) != ".so" {
			return fmt.Errorf("%w: %q is not a .so file", ErrInvalidPlugin, mc.Plugins[i])
		}
		if slices.Contains(names[:i], name) {
			return fmt.Errorf("%w: %q is used twice", ErrInvalidPlugin, name)
		}
	}
	return nil
}

// pluginNames returns the names of the plugins without their directories.
func (mc *ModuleConfig) pluginNames() []string {
	out := make([]string, 0, len(mc.Plugins))
	for _, file := range mc.Plugins {
		out = append(out, filepath.Base(file))
	}
	return out
}

// generatePluginMain writes the main program of a module with plugins and without a
// template.
func generatePluginMain(module ModuleConfig, files []*compiler.File) error {
	code, err := compiler.CompilePluginMain(module.Name, module.pluginNames(), pluginPackages(module, files))
	if err != nil {
		return err
	}
	dir := filepath.Join(module.Destination, "cmd")
	if err := WriteFile(filepath.Join(dir, "main.go"), code, 0644); err != nil {
		return err
	}
	return Format(dir, "main.go")
}

// pluginPackages returns the packages of the files with their services.
func pluginPackages(module ModuleConfig, files []*compiler.File) []*compiler.Package {
	out := make([]*compiler.Package, 0, len(files))
	for _, file := range files {
		importPath := path.Join(module.Mod, strings.Replace(file.FilePath, module.Mod, "", 1))
		i := slices.IndexFunc(out, func(p *compiler.Package) bool { return p.Path == importPath })
		if i == -1 {
			i = len(out)
			out = append(out, &compiler.Package{Alias: "_", Path: importPath})
		}
		for _, service := range file.Services {
			// There is nothing to register without methods.
			if len(service.Rpcs) == 0 {
				continue
			}
			out[i].Alias = fmt.Sprintf("api%d", i+1)
			out[i].Services = append(out[i].Services, service.GoName)
		}
	}
	return out
}

// readPlugins returns the content of the plugins of a module by their names.
func readPlugins(module ModuleConfig) (map[string][]byte, error) {
	out := make(map[string][]byte, len(module.Plugins))
	for _, file := range module.Plugins {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidPlugin, err)
		}
		out[filepath.Base(file)] = data
	}
	return out, nil
}

// copyExistingPlugins copies the plugins of a module that are already built.
// Source code can be generated before there are any.
func copyExistingPlugins(module ModuleConfig) error {
	module.Plugins = slices.DeleteFunc(slices.Clone(module.Plugins), func(file string) bool {
		_, err := os.Stat(file)
		return errors.Is(err, os.ErrNotExist)
	})
	plugins, err := readPlugins(module)
	if err != nil {
		return err
	}
	return writePlugins(module, plugins)
}

// writePlugins writes plugins to their directory next to the binary of a module.
func writePlugins(module ModuleConfig, plugins map[string][]byte) error {
	if len(plugins) == 0 {
		return nil
	}

	dir := filepath.Join(module.Destination, compiler.PluginDirectory)
	if err := EnsureDirectory(dir, 0755); err != nil {
		return err
	}
	for name, data := range plugins {
		if err := WriteFile(filepath.Join(dir, name), data, 0755); err != nil {
			return fmt.Errorf("failed to copy plugin %q: %w", name, err)
		}
	}
	return nil
}
