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
| `protov compile -f <file> -o <directory>` | Generates the code of one or more files. `--rpc none` generates services without vRPC |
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
| `@pattern` | The pattern of the requests. Parameters such as `:id` fill the fields with these names |
| `@query` | Names of fields that come from the query string, such as `@query page tags` |
| `@method` | The method of the requests |
| `@ok` | The status of a successful response |
| `@error` | The pattern of an error and its status, such as `@error not_found 404`. In front of a service it applies to all methods. A method can replace it |

Errors without a status are answered with 500. An error with a pattern is created with `vrpc.NewError`.

### Values in the address

A field can come from the path or the query string:

    // @pattern GET /users/:group/list
    // @query page tags
    rpc List(ListRequest) returns (Users);

`GET /users/admins/list?page=2&tags=a&tags=b` fills the fields `group`, `page` and `tags`. All other fields come from the body. Protov generates the code for it, which uses the package `params` of vRPC and no reflection.

- Names are the ones in the protobuf file or in JSON. In the address they are written as in the comment.
- Text, numbers, booleans, enums as numbers, and bytes can be in an address, and lists of them in a query string. For other types, or without such a field, Protov reports an error.
- Values of the query string are optional. An empty one counts as not given, unless the field is text or bytes.
- If the body has another value for the same field, or the query string has several for a field that is not a list, the request is answered with status 400.

This needs vRPC 1.1.0 or later. Without vRPC, the names are in `Queries` of the options of a method.

### Registration

A handler calls the service with the name `<service>.<method>`, such as `Users.Get`, in the container of [Vedio](https://github.com/vedadiyan/vedio). There are three ways to register it.

**By default,** the generated code registers the handlers in an `init` function. The services must already be in vedio at this time, or the program panics. Register them in a package that is initialized earlier. That package cannot use the generated types.

**With `@register explicit`** in front of the service, you decide when. Protov generates a function instead of `init`:

    // @register explicit
    service Users {

    func RegisterUsers() error

Register the methods with vedio first, then the handlers, and then call `vrpc.Bind`:

    err := errors.Join(
        vedio.RegisterAnnonymous[func(context.Context, *users.GetUserRequest) (*users.User, error)](
            vedio.WithName("Users.Get"),
            vedio.WithGenerator(func() (func(context.Context, *users.GetUserRequest) (*users.User, error), error) {
                return getUser, nil
            }),
        ),
        users.RegisterUsers(),
    )

**With a plugin,** the generated code loads a shared object, which puts the services into vedio. See [Plugins](#plugins).

### Without vRPC

vRPC is optional. The key `rpc` of a module in `mod.yml` sets how services are generated:

    modules:
      - name: app
        rpc: none

| Value | Services |
|---|---|
| `vrpc` | Handlers for vRPC. This is the default |
| `none` | Interfaces that depend on no RPC library |

`protov compile` has the option `--rpc` with the same values. With `none`, Protov generates these for a service named `Users`, instead of handlers:

| Name | Purpose |
|---|---|
| `UsersService` | The interface that you implement. Requests and responses have headers |
| `UsersServer` | The interface of the server, which you implement for your transport |
| `BuildUsers(server, service)` | Connects both. It decodes requests and encodes responses with Protolizer |
| `UsersRpcOptions` | The custom options and the comments of a method, such as `Options.Pattern`, and the statuses in `Errors` |

The server decides what the comments mean, and passes on encoded messages. `@register` has no effect, and methods with streams are an error.

Plugins are loaded in the same way as with vRPC. The main template connects the services.

## Plugins

List the shared objects in `mod.yml`:

    modules:
      - name: app
        destination: out/app
        mod: example.com/app
        go: 1.27.0
        protos: [users.proto]
        dependencies:
          - github.com/vedadiyan/protolizer v1.3.0
          - github.com/vedadiyan/vedio v1.1.0
          - github.com/vedadiyan/vrpc v1.0.0
        mainTemplate: [/path/to/main.go.tmpl]
        plugins: [users.so]

A plugin is a `main` package that puts the services into vedio in its `init` function. It can have its own types, because vRPC maps them by the names of their fields:

    func init() {
        err := vedio.RegisterAnnonymous[func(context.Context, GetUserInput) (*User, error)](
            vedio.WithName("Users.Get"),
            vedio.WithGenerator(func() (func(context.Context, GetUserInput) (*User, error), error) {
                return getUser, nil
            }),
        )
        if err != nil {
            panic(err)
        }
    }

    func main() {}

Build it with:

    go build -buildmode=plugin -trimpath -o users.so .

The generated package of the service loads the plugins from the directory `lib` next to the program, which runs their `init` functions. Then it registers the handlers:

    func init() {
        // ...
        for _, name := range []string{"users.so"} {
            if _, err := plugin.Open(filepath.Join(filepath.Dir(executable), "lib", name)); err != nil {
                panic(fmt.Errorf("cannot load plugin %q: %w", name, err))
            }
        }
    }

    func init() {
        if err := vrpc.RegisterHandler[GetUserRequest, User]("Users.Get", "/users/:id", vrpc.WithMethod("GET"), vrpc.WithParams(...)); err != nil {
            panic(err)
        }
    }

The main template must import this package. `protov module build` copies the plugins to `lib`. With `--source` it does the same for those that exist. The program panics if a plugin is missing or does not fit, or if it does not provide a service.

Go has strict rules for plugins:

- They work on Linux, FreeBSD and macOS, and need cgo and a C compiler. There are none on Windows. Set `GOOS` in `environment` there to generate code with `--source`.
- The program and its plugins need the same version of Go, the same build flags such as `-tags`, and `-trimpath`, which Protov adds itself.
- Packages that both use need the same version. List these versions in `dependencies`. The error message names the package that differs.
- Plugins cannot use the generated types. Use separate types. The same applies to packages that are replaced by a directory.
- Images are based on Debian instead of Alpine, because plugins need the C library of GNU. It must not be older than the one of the system that built the program.

A comment `@generate <template>` in front of a service runs another template from the template directory.

## Limitations

- `fixed32` and `fixed64` are signed in Go, so very large values become negative.
- A field of a `oneof` with a zero value is not encoded.
- Groups are not supported, and extensions only as options.
- Messages in Google's packages, such as `Timestamp`, have no generated code for Protolizer. `protov module build` generates it, but `protov compile` does not.
- `protov install` does not extract the include files on Linux and macOS. They are not needed for the files that come with protobuf.
- Methods with streams are generated, but vRPC rejects them. Without vRPC, Protov does.
- Only code of `protov module build` loads plugins. With `protov compile`, use `@register explicit` and call `plugin.Open` first.

## Documentation

- [Architecture](docs/architecture.md)
- [Changelog](CHANGELOG.md) and [roadmap](ROADMAP.md)
- [Contributing](CONTRIBUTING.md), [Code of Conduct](CODE_OF_CONDUCT.md), [governance](GOVERNANCE.md), [maintainers](MAINTAINERS.md) and [adopters](ADOPTERS.md)
- [Security](SECURITY.md) and [releases](RELEASE.md)

## License

Protov is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
