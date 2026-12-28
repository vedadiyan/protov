# Architecture

| Package | Responsibility |
|---|---|
| `cmd` | The entry point |
| `cmd/options` | The commands `compile`, `module`, `pull` and `install` |
| `internal/compiler` | Reads protobuf files and generates Go code with the templates in `templates` |
| `internal/system` | Installation, and access to the system |

## Compiling a file

1. `Parse` compiles the file with [protocompile](https://github.com/bufbuild/protocompile). Imports are searched in the directory of the file or its root, in the include directory of Protov, and among the files that come with protobuf.
2. The descriptors are converted to `File`, `Message`, `Field`, `Enum` and `Service`, which hold everything the templates need.
3. `Compile` runs the templates.
4. `gofmt` and `goimports` format the code and remove imports that are not used.
5. Templates named in `@generate` comments of services are run.

## Generated code

Every message has the methods that the static codec of [Protolizer](https://github.com/vedadiyan/protolizer) needs: `Init`, `Type`, `Encode`, `Decode` and `IsZero`. Services are registered with [vRPC](https://github.com/vedadiyan/vrpc) by an `init` function, or by a function that the program calls. Without vRPC, another template is used. It generates interfaces for the server and the service.

## Building a module

`protov module build` compiles the files of a module, and the packages they import into the directory `autogen`. It then runs the templates for the main package and builds the binary.

If the module has plugins, the generated packages with services load them in an `init` function, in front of the one that registers the handlers.
