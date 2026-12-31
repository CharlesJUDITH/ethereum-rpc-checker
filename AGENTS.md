# AGENTS.md

Guidance for AI coding agents, and a quick orientation for human contributors.
User documentation is in [README.md](README.md).

## Overview

A small Go service that calls a JSON-RPC method on a list of blockchain endpoints and exports the results as Prometheus metrics. With `-once` it checks once and prints JSON instead.

| Path | Responsibility |
| --- | --- |
| `cmd/ethereum-rpc-checker` | Flags, exit codes, HTTP server, shutdown, `-once` output |
| `internal/config` | YAML loading, defaults, validation, URL masking |
| `internal/checker/checker.go` | Check loop, metrics, `Result` |
| `internal/checker/rpc.go` | Minimal JSON-RPC client |
| `examples` | Compose stack with Prometheus, alert rules and a Grafana dashboard |

## Commands

```sh
go build ./cmd/ethereum-rpc-checker
go test ./...
go test -race ./...   # needs cgo and a C compiler
gofmt -l .            # must print nothing
go vet ./...
go mod tidy -diff     # must print nothing
```

CI runs all of these except the build, plus `govulncheck`. The Go version is set in `go.mod` and in the `Dockerfile`; keep them equal.

## Rules

- **Never expose endpoint URLs.** They often contain API keys in the path, query or user info. Use `config.MaskURL` for logs, and pass errors from `net/http` and `net/url` through `stripURL`, because they embed the URL.
- **These are public interfaces; do not rename or remove them casually:** metric names and labels, configuration keys, flags, exit codes, and the JSON fields of `-once`.
- **Existing configuration files must keep working.** A plain number means minutes for `interval` and seconds for `timeout`. New durations require a unit.
- **`chain_id` stays an empty label when it is not configured.** Prometheus treats that as absent, which keeps existing series unchanged.
- **Read the block age limit with `Config.BlockAgeLimit`,** never from the fields. An endpoint that omits `max_block_age` inherits the global limit, and `0s` turns the check off.
- **Never record the block number of the wrong chain.** Verify `chain_id` before setting block metrics.
- **Environment variables are expanded only in endpoint URLs, after YAML parsing.** Errors may name the variable, never its value.
- **Retry only transient failures** (network errors and HTTP 5xx), once, within the check timeout. Mark them with `transientError`.
- **With `-once`, stdout contains only JSON.** Logs go to stderr.
- **Keep dependencies minimal.** go-ethereum was removed on purpose, because it brought many transitive packages and vulnerabilities for a single POST request.
- Tests use `httptest` servers and must not need network access.

## Common changes

- **New setting:** add the field, default and validation in `internal/config/config.go`, then update `config.example.yaml`, the README table and the tests. Unknown keys are rejected, so documentation and code must match.
- **New metric:** register it in `checker.New`, set it in `check`, then update the README table and the tests. Add it to the Grafana dashboard if it helps users.

## Releases

Pushing a tag publishes a GitHub release and a Docker image, so only tag when a maintainer asks. Tags such as `v1.2.3-beta` become pre-releases and do not move the Docker `latest` tag.
