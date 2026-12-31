# ethereum-rpc-checker
![GitHub release (latest by date)](https://img.shields.io/github/v/release/charlesjudith/ethereum-rpc-checker)
[![CI](https://github.com/CharlesJUDITH/ethereum-rpc-checker/actions/workflows/ci.yaml/badge.svg)](https://github.com/CharlesJUDITH/ethereum-rpc-checker/actions/workflows/ci.yaml)

## Table of Contents

- [Introduction](#introduction)
- [Features](#features)
- [Installation](#installation)
- [Usage](#usage)
- [Configuration](#configuration)
- [Metrics](#metrics)
- [Development](#development)

## Introduction

`ethereum-rpc-checker` is a Go application designed to check ETH RPC endpoints and the latest block on an RPC endpoint. It supports deployment in Docker containers and integrates with Prometheus for metrics collection.

## Features

- **Dockerized**: Easily deployable using Docker.
- **Prometheus Integration**: Health, block number and latency metrics for each endpoint.
- **Configurable**: Flexible configuration via `config.yaml`.

## Installation

### Prerequisites

- Go 1.27.5 or later, or Docker

### Clone the repository

```sh
git clone https://github.com/charlesjudith/ethereum-rpc-checker.git
cd ethereum-rpc-checker
```
### Build the application

```sh
go build -o ethereum-rpc-checker ./cmd/ethereum-rpc-checker
```

### Run the application

```sh
cp config.example.yaml config.yaml # then edit it
./ethereum-rpc-checker
```

## Using Docker

### Build Docker image

```sh
docker build -t ghcr.io/charlesjudith/ethereum-rpc-checker:latest .
```

### Run Docker container

```sh
docker run -d -p 8080:8080 -v "$PWD/config.yaml:/config.yaml:ro" ghcr.io/charlesjudith/ethereum-rpc-checker:latest
```

The container runs as a non-root user (UID 65532), which must be able to read the mounted `config.yaml`.

## Usage

```
ethereum-rpc-checker [options]

  -config string   Path to configuration file (default "config.yaml")
  -debug           Enable verbose output
  -version         Print the version and exit
  -help            Display the help message
```

Endpoints are checked at startup, then at every interval. API keys in endpoint URLs are never logged.

## Configuration

See [config.example.yaml](config.example.yaml) for a complete example.

| Setting | Default | Description |
| --- | --- | --- |
| `endpoints` | required | List of RPC endpoints to monitor |
| `endpoints[].name` | required | Unique name, used as the `endpoint` metric label |
| `endpoints[].url` | required | `http://` or `https://` URL |
| `interval` | `5` | Minutes between checks |
| `timeout` | `30` | Seconds allowed for each check |
| `method` | `eth_blockNumber` | RPC method to call, without parameters |
| `debug` | `false` | Verbose output |
| `prometheus.address` | `:8080` | Address of the metrics server |

An endpoint is healthy when the call returns a result. The block number is only recorded for methods ending in `_blockNumber`.

## Metrics

Metrics are served on `/metrics`, for example http://localhost:8080/metrics. `/healthz` tells whether the checker itself is running.

| Metric | Description |
| --- | --- |
| `blockchain_rpc_healthy` | 1 if the last check succeeded, otherwise 0 |
| `blockchain_block_number` | Last block number received |
| `blockchain_rpc_check_duration_seconds` | Duration of the last check |
| `blockchain_rpc_last_success_timestamp_seconds` | Unix time of the last successful check |

## Development

```sh
go vet ./...
go test -race ./...
```
