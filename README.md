# ethereum-rpc-checker

[![CI](https://github.com/CharlesJUDITH/ethereum-rpc-checker/actions/workflows/ci.yaml/badge.svg)](https://github.com/CharlesJUDITH/ethereum-rpc-checker/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/CharlesJUDITH/ethereum-rpc-checker)](https://github.com/CharlesJUDITH/ethereum-rpc-checker/releases/latest)
[![License: AGPL v3](https://img.shields.io/badge/license-AGPL--v3-blue)](LICENSE)

Know when an Ethereum RPC endpoint is down, slow or stuck on an old block.

`ethereum-rpc-checker` calls your endpoints at a regular interval and exports their health, block number and response time to Prometheus. It can also check them once and print JSON, for scripts, CI jobs and AI agents. It works with any EVM chain that speaks JSON-RPC over HTTP.

## Quick start

Create a `config.yaml`:

```yaml
endpoints:
  - name: publicnode
    url: https://ethereum-rpc.publicnode.com
```

Start the checker:

```sh
docker run --rm -p 8080:8080 -v "$PWD/config.yaml:/config.yaml:ro" \
  ghcr.io/charlesjudith/ethereum-rpc-checker:latest
```

Read the metrics:

```console
$ curl -s localhost:8080/metrics | grep ^blockchain
blockchain_block_number{chain_id="",endpoint="publicnode"} 2.6747343e+07
blockchain_rpc_check_duration_seconds{chain_id="",endpoint="publicnode"} 0.16983875
blockchain_rpc_healthy{chain_id="",endpoint="publicnode"} 1
blockchain_rpc_last_success_timestamp_seconds{chain_id="",endpoint="publicnode"} 1.7986848051305249e+09
```

The container runs as UID 65532, which must be able to read `config.yaml`.

### Other ways to install

- **Binary:** download one for Linux or macOS from the [releases page](https://github.com/CharlesJUDITH/ethereum-rpc-checker/releases/latest).
- **With Go:**

  ```sh
  go install github.com/CharlesJUDITH/ethereum-rpc-checker/cmd/ethereum-rpc-checker@latest
  ```

- **From source:**

  ```sh
  git clone https://github.com/CharlesJUDITH/ethereum-rpc-checker.git
  cd ethereum-rpc-checker
  go build ./cmd/ethereum-rpc-checker
  ./ethereum-rpc-checker -config config.example.yaml
  ```

The last two need the Go version in [go.mod](go.mod) or later.

## Configuration

Only `endpoints` is required. [config.example.yaml](config.example.yaml) shows every setting.

| Setting | Default | Description |
| --- | --- | --- |
| `endpoints[].name` | required | Unique name, used as the `endpoint` metric label |
| `endpoints[].url` | required | `http://` or `https://` URL |
| `endpoints[].chain_id` | not checked | Expected chain ID, for example `1` for Ethereum mainnet |
| `endpoints[].max_block_age` | global `max_block_age` | Overrides the global limit for this endpoint. `0s` turns the check off |
| `interval` | `5m` | Time between checks, at least `1s`. A plain number means minutes |
| `timeout` | `30s`, or `interval` if shorter | Time allowed for each check. A plain number means seconds |
| `method` | `eth_blockNumber` | RPC method to call, without parameters |
| `max_block_age` | not checked | Oldest acceptable latest block, for example `2m`. The unit is required |
| `debug` | `false` | Verbose logs, same as the `-debug` flag |
| `prometheus.address` | `:8080` | Address of the metrics server |

An endpoint is healthy when the call returns a result in time. After a network error or an HTTP 5xx status, the checker waits a second and tries once more, within the same `timeout`. Block numbers are only recorded for methods ending in `_blockNumber`.

### Stuck nodes

A node that stops syncing still answers, with an old block. Set `max_block_age` to mark it unhealthy. The check then also calls `eth_getBlockByNumber`, which adds a request per endpoint.

Choose a value well above the block time of the chain. `2m` suits Ethereum mainnet, which has a block about every 12 seconds. Endpoints on a slower or faster chain can set their own limit:

```yaml
max_block_age: 2m
endpoints:
  - name: mainnet
    url: https://ethereum-rpc.publicnode.com
  - name: optimism # a block every 2 seconds
    url: https://optimism-rpc.publicnode.com
    max_block_age: 30s
```

The clock of the machine running the checker must be accurate.

### Several chains

Set `chain_id` to catch endpoints that point at the wrong network. The check then also calls `eth_chainId`, and fails if the chain is different. This doubles the number of requests to that endpoint.

```yaml
endpoints:
  - name: mainnet
    url: https://ethereum-rpc.publicnode.com
    chain_id: 1
  - name: optimism
    url: https://optimism-rpc.publicnode.com
    chain_id: 10
interval: 15s
```

### API keys

Keep keys out of the file with environment variables. `${NAME}` works in endpoint URLs, and the checker refuses to start if the variable is missing or empty.

```yaml
endpoints:
  - name: infura
    url: https://mainnet.infura.io/v3/${INFURA_KEY}
```

With Docker, pass the variable with `-e INFURA_KEY`. Logs only ever show the scheme and host of a URL.

## Monitoring

| Metric | Description |
| --- | --- |
| `blockchain_rpc_healthy` | 1 if the last check succeeded, otherwise 0 |
| `blockchain_block_number` | Last block number received |
| `blockchain_rpc_check_duration_seconds` | Duration of the last check |
| `blockchain_rpc_last_success_timestamp_seconds` | Unix time of the last successful check |
| `blockchain_block_timestamp_seconds` | Unix time of the latest block, only with `max_block_age` |

Each metric has an `endpoint` label, and a `chain_id` label that is empty unless the endpoint sets `chain_id`. `/healthz` tells whether the checker itself is running.

The [examples](examples) directory has a complete stack with Prometheus, a Grafana dashboard and [alert rules](examples/alerts.yml) for endpoints that are down, stalled or lagging behind the others:

```sh
docker compose -f examples/compose.yaml up
```

The dashboard is then on http://localhost:3000 and Prometheus on http://localhost:9090.

![Grafana dashboard with endpoint status, block lag, block age and response time](docs/dashboard.png)

*Some endpoints in this screenshot are simulated, to show what failures look like.*

To use the dashboard in your own Grafana, import [examples/grafana/dashboard.json](examples/grafana/dashboard.json) and choose your Prometheus data source. Block lag compares endpoints of the same chain, so it needs at least two of them.

## Scripts and AI agents

`-once` checks every endpoint, prints JSON to stdout and exits. Logs go to stderr.

```console
$ ethereum-rpc-checker -once 2>/dev/null
{
  "healthy": false,
  "method": "eth_blockNumber",
  "endpoints": [
    {
      "endpoint": "publicnode",
      "healthy": true,
      "block_number": 26747343,
      "duration_ms": 169
    },
    {
      "endpoint": "my-node",
      "healthy": false,
      "duration_ms": 1,
      "error": "dial tcp 127.0.0.1:8545: connect: connection refused"
    }
  ]
}
```

With `max_block_age`, each endpoint also has a `block_age_seconds`.

| Exit code | Meaning |
| --- | --- |
| `0` | Every endpoint is healthy |
| `1` | At least one endpoint is unhealthy |
| `2` | The check could not run, for example because of an invalid configuration |

## Contributing

Run `go vet ./...` and `go test ./...` before opening a pull request. [AGENTS.md](AGENTS.md) describes the code layout and project rules, for both people and AI coding agents.

## License

[GNU AGPL v3](LICENSE)
