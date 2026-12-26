# Security self-assessment

Written by the project. It is not an independent audit.

## Metadata

| | |
|---|---|
| Software | https://github.com/vedadiyan/protov |
| Language | Go |
| Security provider | No. Protov is a tool that developers run |
| Dependencies | `go.mod`. An SBOM is attached to each release |

## Overview

Protov generates Go code from protobuf files. It runs on the computer of a developer or in CI, with the permissions of the user.

### Actors

- **The user** provides the files, the configuration and the templates, and is trusted.
- **Repositories** given to `protov pull` are trusted by the user.
- **GitHub and the Go module proxy** provide the files for `protov install`.

### Goals

- Generated files are written to the output directory.

### Non-goals

- Protection from malicious protobuf files, templates or configurations. They end up in code that is run.

## Security functions

- Tools are started without a shell.
- Files are limited to 100 MiB, and tools to 30 seconds.
- Downloads use HTTPS.

## Known risks

- `protov install` does not verify a checksum or a signature of the files it downloads.
- `protov pull` uses the latest commit of a repository, not a fixed version.
- `@embed` comments include any file that the user can read.
- A build with `protov module build` replaces everything in the output directory.

## Development practices

Pull requests are tested with the race detector, vetted, and scanned with `govulncheck` and CodeQL. Dependabot proposes updates. CI actions are pinned to commits. Releases have a signed provenance attestation.

## Security issues

See [SECURITY.md](../SECURITY.md).
