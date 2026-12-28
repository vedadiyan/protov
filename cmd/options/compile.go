package options

import (
	"errors"
	"fmt"

	flaggy "github.com/vedadiyan/flaggy/pkg"

	"github.com/vedadiyan/protov/internal/compiler"
)

var (
	// ErrNoFiles is returned if there are no files to compile.
	ErrNoFiles = errors.New("no files provided")
	// ErrNoOutput is returned if there is no output directory.
	ErrNoOutput = errors.New("output directory not specified")
	// ErrBatchFail is returned if at least one file could not be compiled.
	ErrBatchFail = errors.New("batch compilation failed")
)

// Compile is the command that compiles protobuf files to Go.
type Compile struct {
	// Files lists the paths of the protobuf files.
	Files []string `long:"--file" short:"-f" help:"a list of files to be compiled like: -f a.proto -f b.proto"`
	// Output is the directory for the generated files.
	Output string `long:"--out" short:"-o" help:"output directory where the compiled files should be saved"`
	// RPC is the way in which services are generated: vrpc, which is the default, or
	// none.
	RPC string `long:"--rpc" help:"how services are generated: vrpc (default), or none for interfaces without a library"`
	// Help shows the help.
	Help bool `long:"help" help:"shows help"`
}

// Run compiles the files.
func (c *Compile) Run() error {
	if c.Help {
		flaggy.PrintHelp()
		return nil
	}

	if err := c.validate(); err != nil {
		flaggy.PrintHelp()
		return err
	}

	if err := c.checkPrerequisites(); err != nil {
		return fmt.Errorf("prerequisite check failed: %w", err)
	}

	return c.compileFiles()
}

// validate returns an error if a file or the output directory cannot be used.
func (c *Compile) validate() error {
	if len(c.Files) == 0 {
		return ErrNoFiles
	}

	for i, file := range c.Files {
		if err := ValidateProtoFile(file); err != nil {
			return fmt.Errorf("invalid file at index %d: %w", i, err)
		}
	}

	if err := compiler.RPC(c.RPC).Validate(); err != nil {
		return err
	}

	if len(c.Output) == 0 {
		return ErrNoOutput
	}

	if err := ValidateOutputPath(c.Output); err != nil {
		return fmt.Errorf("invalid output directory: %w", err)
	}

	return nil
}

// checkPrerequisites returns an error if a tool that formats Go code is
// missing.
func (c *Compile) checkPrerequisites() error {
	return CheckTools([]string{"gofmt", "goimports"})
}

// compileFiles compiles every file. It continues after an error and returns all
// errors.
func (c *Compile) compileFiles() error {
	var errors []error

	for _, file := range c.Files {
		if err := c.compileFile(file); err != nil {
			errors = append(errors, fmt.Errorf("failed to compile %q: %w", file, err))
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("%w: %v", ErrBatchFail, errors)
	}

	return nil
}

// compileFile compiles a file and runs the templates of its services.
func (c *Compile) compileFile(protoPath string) error {
	ast, err := CompileFile(protoPath, "", c.Output, func(file *compiler.File) {
		file.RPC = compiler.RPC(c.RPC)
	})
	if err != nil {
		return err
	}

	return c.processCodeGeneration(ast)
}

// processCodeGeneration runs the templates that the services of the files ask
// for.
func (c *Compile) processCodeGeneration(ast *compiler.AST) error {
	for _, file := range ast.Files {
		outputDir := c.Output
		if file.FilePath != "" {
			outputDir = c.Output + "/" + file.FilePath
		}

		if err := ProcessServiceCodeGeneration(file, ast, outputDir); err != nil {
			return fmt.Errorf("code generation failed for %q: %w", file.FileName, err)
		}
	}

	return nil
}
