# Contributing

## Setup

You need Go 1.26 or later. staticcheck is pinned in `tools/go.mod`, a module of its own, so that the package's `go.mod` has no requirements.

```sh
gofmt -l .                                        # lists the files that need formatting: it must print nothing
go vet ./...
go tool -modfile=tools/go.mod staticcheck ./...
go test ./...
go build ./...
go mod tidy -diff && go -C tools mod tidy -diff   # go.mod and go.sum are tidy
```

The fuzz test compares `SignUserIDWithKey` with a reference that follows the rules on UTF-16 code units, as JavaScript does. Run it for a while after you change how IDs or keys are checked:

```sh
go test -run '^$' -fuzz FuzzSignUserIDWithKey -fuzztime 2m
```

It saves an input that fails in `testdata/fuzz/`. Commit that file with the fix.

## The API client

`api.go` has one method of `Client` for each operation of the API. `go run ./internal/apigen` generates it from `testdata/openapi.json`, a copy of the API's OpenAPI file. Never change `api.go` by hand. Change the generator, or the copy of the OpenAPI file, then make `api.go` again:

```sh
curl -fsSL https://ottertrail.dev/openapi.json -o testdata/openapi.json   # the newest version of the API
go generate ./...                                                          # writes api.go again
go test ./...
```

Two tests keep the client in step with the OpenAPI file:

- `TestAPIGoIsCurrent` fails when `api.go` is not what the generator makes of `testdata/openapi.json`.
- `TestEveryOperationHasAMethod` calls each method against a test server. It checks the HTTP method and the path of each operation. It also fails when a method names an operation that the file does not have.

Generated code is easier to keep in step with 76 operations than code written by hand. The code that sends requests, `client.go`, is written by hand.

## Commits

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/), for example `feat: add Track` or `fix: trim tabs in user IDs`.

## Go versions

The package supports the Go releases that the Go team supports: the two newest. When a new one comes out, add it to the matrix in `.github/workflows/ci.yaml`, remove the oldest, and raise the `go` line of `go.mod` and `tools/go.mod` to the oldest one that is left.

## Releasing

Versions follow [semantic versioning](https://semver.org/). The GitHub releases are the changelog: there is no `CHANGELOG.md`. Go takes a module's version from its Git tag, so no file holds the version.

1. Push the commits to `main`.
2. Wait until CI passes on the last commit.
3. Push the tag: `git tag v0.1.0 && git push origin v0.1.0`.

The release workflow checks that the tag is a version that Go accepts, such as `v1.2.3` or `v1.2.3-beta.1`. It runs the tests and creates a GitHub release with generated notes. Then it asks the Go module proxy for the version, so that pkg.go.dev shows it. A version with a hyphen is marked as a prerelease, and `go get` takes it only when it is asked for by name.

A run that failed can run again: a GitHub release that exists already is kept, and asking the proxy again does no harm.

A tag is final. The Go module proxy and the checksum database keep the first content of each version, so never move or delete a tag. Fix a bad release with a new patch version, and add a `retract` directive for the bad one to `go.mod`.

Version 2 and later need a module path that ends in `/v2`, `/v3`, and so on. The release workflow refuses a `v2` tag until the module path in `go.mod` ends in `/v2`.
