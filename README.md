# Protov

Protov generates Go code from protobuf files, for use with [Protolizer](https://github.com/vedadiyan/protolizer) and [vRPC](https://github.com/vedadiyan/vrpc). It does not need `protoc`.

## Installation

Protov needs Go and `goimports`:

    go install golang.org/x/tools/cmd/goimports@latest
    git clone https://github.com/vedadiyan/protov
    cd protov
    go build -o protov ./cmd

On Windows, use `-o protov.exe`. `protov install` then copies the program to the directory `protov` in your home directory, adds it to the search path, and downloads the include files of `protoc`.

## Example

    syntax = "proto3";

    package users;

    option go_package = "example.com/app/users";

    message GetUserRequest {
      int64 id = 1;
    }

    message User {
      int64 id = 1;
      string name = 2;
    }

    service Users {
      // @pattern /users/:id
      // @method GET
      rpc Get(GetUserRequest) returns (User);
    }

Generate the code:

    protov compile -f users.proto -o .

The file is written to `example.com/app/users/users.pb.go`, below the output directory. Use it with Protolizer:

    data, err := protolizer.StaticCodec().Marshal(&users.User{Id: 42, Name: "Ann"})

## Commands

| Command | Effect |
|---|---|
| `protov compile -f <file> -o <directory>` | Generates the code of one or more files |
| `protov module init` | Creates the configuration `mod.yml` |
| `protov module build` | Generates and builds the modules in `mod.yml`. `--source` keeps the source code and does not build it |
| `protov module dockerize --tag <tag>` | Builds images of the modules |
| `protov pull proto --repo <address>` | Gets protobuf files to import |
| `protov pull template --repo <address>` | Gets templates |
| `protov install` | Installs Protov for the current user |

## Types

| Protobuf | Go |
|---|---|
| `int32`, `sint32`, `fixed32`, `sfixed32` | `int` |
| `int64`, `sint64`, `fixed64`, `sfixed64` | `int64` |
| `uint32`, `uint64` | `uint`, `uint64` |
| `float`, `double` | `float32`, `float64` |
| `bool`, `string`, `bytes` | `bool`, `string`, `[]byte` |
| Enums | A type with a constant for each value, such as `Status_OK` |
| Messages | A pointer to a struct |
| `repeated T` | A slice of values, also for messages |
| `map<K, V>` | A map, with pointers to messages |
| `optional T` | A pointer, except for `bytes` |

Names are converted to `CamelCase`. Fields named like a method of the generated types get an underscore, such as `Type_`. Messages and enums inside other messages get their own name without the outer one.

Default values are set by `Init`, which Protolizer calls when it decodes a message. Fields with a default value are always encoded.

## Imports

Imports are relative to the directory of the file. To use another directory, put an empty file named `.root` in it. It must contain the file, directly or further below. Files from `protov pull proto` and those that come with protobuf are found as well.

`protov compile` generates only the given files. `protov module build` also generates the packages they import.

## Services

Comments in front of a method describe the handler for [vRPC](https://github.com/vedadiyan/vrpc):

| Comment | Meaning |
|---|---|
| `@pattern` | The pattern of the requests |
| `@method` | The method of the requests |
| `@ok` | The status of a successful response |

The generated code registers a handler for the service named `<service>.<method>`, such as `Users.Get`, when the program starts. That service must already be registered with [Vedio](https://github.com/vedadiyan/vedio) at this time, or the program panics. Register it in the `init` function of a package that is initialized earlier.

A comment `@generate <template>` in front of a service runs another template from the template directory.

## Limitations

- `fixed32` and `fixed64` are signed in Go, so very large values become negative.
- A field of a `oneof` with a zero value is not encoded.
- Groups are not supported, and extensions only as options.
- Messages in Google's packages, such as `Timestamp`, have no generated code for Protolizer. `protov module build` generates it, but `protov compile` does not.
- `protov install` does not extract the include files on Linux and macOS. They are not needed for the files that come with protobuf.
- Methods with streams are generated, but vRPC rejects them.

## Documentation

- [Architecture](docs/architecture.md)
- [Changelog](CHANGELOG.md) and [roadmap](ROADMAP.md)
- [Contributing](CONTRIBUTING.md), [Code of Conduct](CODE_OF_CONDUCT.md), [governance](GOVERNANCE.md), [maintainers](MAINTAINERS.md) and [adopters](ADOPTERS.md)
- [Security](SECURITY.md) and [releases](RELEASE.md)

## License

Protov is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
