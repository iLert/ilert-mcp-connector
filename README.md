# ilert MCP Connector

[![CI](https://github.com/iLert/ilert-mcp-connector/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/iLert/ilert-mcp-connector/actions/workflows/ci.yml)

The ilert MCP Connector is a small HTTP service that you run inside your own network, next to your
Kafka, MySQL, PostgreSQL, ClickHouse and Redis. It connects to them with credentials you provide and
answers a fixed set of read-only questions about them as JSON: topics and consumer lag, databases,
tables and column definitions, server metrics, running queries, replication state and Redis keys. It
is designed to be used with ilert and MCP servers, so that an AI agent can inspect these systems during
an incident without direct access to them. Callers cannot send their own SQL or commands, and every
endpoint except the health, version and metrics endpoints requires a token.

## Requirements

- A container runtime (Docker, Kubernetes, ...) for the published image, which is built for `linux/amd64`.
- Network access from the connector to each system you enable.
- For each system, a database user for the connector; see [Database users](#database-users).
- Building from source: Go 1.27.4 or later and a C compiler. The Kafka client links librdkafka through
  cgo, so `CGO_ENABLED=0` builds do not work; on musl-based systems such as Alpine, build with `-tags musl`.

## Install

The image is published to the GitHub Container Registry:

```sh
docker pull ghcr.io/ilert/ilert-mcp-connector:latest
```

Pin a released version (or a digest) in production; see [Versioning](#versioning). To build the
image or the binary yourself:

```sh
docker build -t ilert-mcp-connector .
# or
go build -o ilert-mcp-connector .
```

## Quick start

Run the connector against a PostgreSQL database, then call it:

```sh
export AUTH_TOKEN="$(openssl rand -hex 32)"

docker run --rm -p 8383:8383 \
  -e AUTH_TOKEN \
  -e POSTGRES_ENABLED=true \
  -e POSTGRES_HOST=postgres.internal.example.com \
  -e POSTGRES_USER=mcp_connector \
  -e POSTGRES_PASSWORD='change-me' \
  -e POSTGRES_DATABASE=app \
  -e POSTGRES_SSLMODE=require \
  ghcr.io/ilert/ilert-mcp-connector:latest
```

```sh
curl -H "Authorization: Bearer $AUTH_TOKEN" http://localhost:8383/ready
curl -H "Authorization: Bearer $AUTH_TOKEN" http://localhost:8383/postgres/databases
curl -H "Authorization: Bearer $AUTH_TOKEN" http://localhost:8383/postgres/databases/app/tables
```

`/ready` connects to every enabled system and reports `ok` or the error for each one.

## Authentication

Every endpoint except `/health`, `/version` and `/metrics` requires the token in the `Authorization`
header, either as `Bearer <token>` or as the bare token. Requests without it, or with a different
token, get `401`.

The token comes from `AUTH_TOKEN`. If `AUTH_TOKEN` is not set, the connector generates a random
64-character hex token at startup and writes it to the log. That token changes on every restart and
anyone who can read the logs can use it, so set `AUTH_TOKEN` (from a secret) for anything other than
a quick test.

The connector serves plain HTTP. Do not expose it to the internet; put it behind a TLS-terminating
proxy or keep it on an internal network that only the MCP server can reach.

## Endpoints

| Method and path | Auth | Description |
| --- | --- | --- |
| `GET /health` | no | Liveness: always `{"status":"healthy"}` |
| `GET /version` | no | Version and commit the binary was built from |
| `GET /metrics` | no | Prometheus metrics of the connector itself |
| `GET /ready` | yes | Connection check for each enabled system; `503` if one fails |
| `GET /kafka/topics` | yes | Topics with partition counts |
| `GET /kafka/topics/:topic` | yes | Partitions of a topic with leader, replicas and ISR |
| `GET /kafka/consumers` | yes | Consumer groups |
| `GET /kafka/consumers/:group` | yes | Members of a consumer group |
| `GET /kafka/consumers/:group/lag` | yes | Committed offset, high watermark and lag per partition |
| `GET /mysql/databases` | yes | Databases |
| `GET /mysql/databases/:database/tables` | yes | Tables of a database |
| `GET /mysql/databases/:database/tables/:table` | yes | Columns (`DESCRIBE`) and table status |
| `GET /mysql/metrics` | yes | InnoDB and global status, global variables, process list, replication, connections, lock waits and `SHOW ENGINE INNODB STATUS` |
| `GET /postgres/databases` | yes | Databases |
| `GET /postgres/databases/:database/tables` | yes | Tables as `schema.table` |
| `GET /postgres/databases/:database/tables/:table` | yes | Columns and statistics; `:table` is `schema.table`, or a bare name in `public` |
| `GET /postgres/metrics` | yes | Sessions, per-database statistics, selected settings, replication, connections, locks and blocked queries, checkpoints, vacuum, long-running and idle-in-transaction sessions (`?session-threshold=<seconds>`, default 60) |
| `GET /clickhouse/databases` | yes | Databases |
| `GET /clickhouse/databases/:database/tables` | yes | Tables of a database |
| `GET /clickhouse/databases/:database/tables/:table` | yes | Columns and table info (engine, rows, bytes, keys) |
| `GET /clickhouse/metrics` | yes | `system.metrics`, `system.events`, `system.asynchronous_metrics`, replicas, processes, merges and mutations |
| `GET /redis/databases` | yes | Database numbers (from `CONFIG GET databases`, `[0]` if not allowed) |
| `GET /redis/databases/:database/keys` | yes | One `SCAN` page; `?pattern=` (default `*`) and `?cursor=` (default `0`) |
| `GET /redis/databases/:database/keys/:key/info` | yes | Type, TTL, size and encoding of a key |
| `GET /redis/databases/:database/values` | yes | Values of up to 20 string keys, `?keys=["a","b"]` (JSON array), each cut at 1 KiB. Only with `REDIS_ENABLE_SENSITIVE_TOOLS=true`, otherwise `403` |
| `GET /redis/info` | yes | `INFO` as key-value pairs |
| `GET /redis/metrics` | yes | `INFO` grouped by section |

The endpoints of a system only exist when that system is enabled.

For PostgreSQL, a `:database` other than `POSTGRES_DATABASE` gets its own short-lived connection, so
the user needs `CONNECT` on that database. Database names in that path must match `[a-zA-Z0-9_-]+`.

## Configuration

All configuration is read from environment variables at startup. Boolean variables are enabled by
`true` or `1`; any other value disables them.

### Server

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8383` | HTTP port, on all interfaces |
| `AUTH_TOKEN` | generated | Token for the protected endpoints. If unset, a random token is generated and logged at startup |
| `LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error`, `fatal`, `panic` or `disabled`; unknown values mean `info` |
| `LOG_FORMAT` | console | `json` writes JSON lines to stdout; anything else writes human-readable logs to stderr |
| `GIN_MODE` | `release` | Mode of the Gin HTTP framework; `debug` adds Gin's debug output |

### Kafka

| Variable | Default | Description |
| --- | --- | --- |
| `KAFKA_ENABLED` | `false` | Enables the `/kafka` endpoints |
| `KAFKA_BROKERS` | `localhost:9092` | Comma-separated bootstrap brokers |
| `KAFKA_CLIENT_ID` | `ilert-mcp-connector` | Kafka client ID |
| `KAFKA_AUTH_TYPE` | `none` | `none`, `PLAIN`, `SCRAM-SHA-256`, `SCRAM-SHA-512`, `SSL` or `SASL_SSL` (case-insensitive). With `KAFKA_USERNAME` and `KAFKA_PASSWORD` set and no auth type, `PLAIN` is used |
| `KAFKA_USERNAME` | | SASL username |
| `KAFKA_PASSWORD` | | SASL password |
| `KAFKA_SSL_CERT_LOCATION` | | Path to the client certificate (PEM) |
| `KAFKA_SSL_KEY_LOCATION` | | Path to the client private key (PEM) |
| `KAFKA_SSL_CA_LOCATION` | | Path to the CA certificate used to verify the brokers |
| `KAFKA_SSL_KEY_PASSWORD` | | Password of an encrypted client key |
| `KAFKA_SSL_INSECURE_SKIP_TLS` | `false` | Disables broker certificate verification. Not for production |
| `KAFKA_LOG_LEVEL` | `6` | librdkafka log level, `0` (emergency) to `7` (debug) |

What each auth type sets up:

- `PLAIN`, `SCRAM-SHA-256`, `SCRAM-SHA-512`: SASL over an unencrypted connection (`SASL_PLAINTEXT`).
- `SSL`: TLS with a client certificate (mutual TLS).
- `SASL_SSL`: SASL `PLAIN` over TLS.

The TLS settings, including `KAFKA_SSL_CA_LOCATION`, are only applied when both
`KAFKA_SSL_CERT_LOCATION` and `KAFKA_SSL_KEY_LOCATION` are set, so `SSL` and `SASL_SSL` need a client
certificate. Without one the connector logs a warning and connects without TLS.

### MySQL

| Variable | Default | Description |
| --- | --- | --- |
| `MYSQL_ENABLED` | `false` | Enables the `/mysql` endpoints |
| `MYSQL_HOST` | `localhost` | Host |
| `MYSQL_PORT` | `3306` | Port |
| `MYSQL_USER` | `root` | User |
| `MYSQL_PASSWORD` | | Password |
| `MYSQL_DATABASE` | | Default database of the connection (optional) |

Connections to MySQL are not encrypted; there is no TLS setting yet.

### PostgreSQL

| Variable | Default | Description |
| --- | --- | --- |
| `POSTGRES_ENABLED` | `false` | Enables the `/postgres` endpoints |
| `POSTGRES_HOST` | `localhost` | Host |
| `POSTGRES_PORT` | `5432` | Port |
| `POSTGRES_USER` | `postgres` | User |
| `POSTGRES_PASSWORD` | | Password |
| `POSTGRES_DATABASE` | `postgres` | Database to connect to |
| `POSTGRES_SSLMODE` | `disable` | `disable`, `allow`, `prefer`, `require`, `verify-ca` or `verify-full` |

The PostgreSQL driver (pgx) also reads the standard libpq variables for anything the settings above do
not cover. For `verify-ca` or `verify-full` against a server whose CA is not in the image's system
store (for example Amazon RDS), mount the CA certificate and set `PGSSLROOTCERT` to its path.

### ClickHouse

| Variable | Default | Description |
| --- | --- | --- |
| `CLICKHOUSE_ENABLED` | `false` | Enables the `/clickhouse` endpoints |
| `CLICKHOUSE_HOST` | `localhost` | Host |
| `CLICKHOUSE_PORT` | `9000` | Port of the native protocol |
| `CLICKHOUSE_USER` | `default` | User |
| `CLICKHOUSE_PASSWORD` | | Password |
| `CLICKHOUSE_DATABASE` | `default` | Default database of the connection |

Connections to ClickHouse are not encrypted; there is no TLS setting yet.

### Redis

| Variable | Default | Description |
| --- | --- | --- |
| `REDIS_ENABLED` | `false` | Enables the `/redis` endpoints |
| `REDIS_HOST` | `localhost` | Host |
| `REDIS_PORT` | `6379` | Port |
| `REDIS_PASSWORD` | | Password (`AUTH` as the default user) |
| `REDIS_ENABLE_SENSITIVE_TOOLS` | `false` | Enables `GET /redis/databases/:database/values`, which returns stored values |

Connections to Redis are not encrypted, and there is no setting for an ACL username.

## Database users

Give the connector its own user with only the privileges below. It never needs to write, and except
where noted it never needs to read rows. Keep in mind that the process lists it reads
(`SHOW PROCESSLIST`, `pg_stat_activity`, `system.processes`) contain the SQL text of other sessions,
which can include literal values from your data. Without the privileges that show other sessions, the
metrics endpoints only show the connector's own sessions.

### PostgreSQL

```sql
CREATE USER mcp_connector WITH PASSWORD 'change-me';
GRANT pg_monitor TO mcp_connector;
GRANT CONNECT ON DATABASE app TO mcp_connector;
-- Column definitions of tables owned by other roles. REFERENCES grants no access to rows.
GRANT REFERENCES ON ALL TABLES IN SCHEMA public TO mcp_connector;
```

`pg_monitor` gives access to all sessions and query texts in `pg_stat_activity` and to the replication
and statistics views. Grant `CONNECT` on every database you want to reach through `:database`.
`information_schema.columns` only lists columns of tables the user holds some privilege on, hence
`REFERENCES` (repeat it for other schemas and databases; tables created later need it again).

### MySQL

```sql
CREATE USER 'mcp_connector'@'%' IDENTIFIED BY 'change-me';
-- All database names, process list, InnoDB status, replication status (global privileges).
GRANT PROCESS, REPLICATION CLIENT, SHOW DATABASES ON *.* TO 'mcp_connector'@'%';
-- Table names, without access to rows.
GRANT SHOW VIEW ON `app`.* TO 'mcp_connector'@'%';
-- Optional: column definitions. MySQL requires SELECT for DESCRIBE, which also allows reading rows.
-- GRANT SELECT ON `app`.* TO 'mcp_connector'@'%';
```

Without `SELECT`, `GET /mysql/databases/:database/tables/:table` returns an error for that database.

### ClickHouse

```sql
CREATE USER mcp_connector IDENTIFIED BY 'change-me';
GRANT SHOW ON *.* TO mcp_connector;
GRANT SELECT ON system.* TO mcp_connector;
```

The connector only reads `system` tables. `SHOW` makes databases and tables visible without access to
their rows.

### Redis and Kafka

Redis: the connector runs `PING`, `SCAN`, `TYPE`, `TTL`, `LLEN`, `SCARD`, `ZCARD`, `HLEN`, `XLEN`,
`MEMORY USAGE`, `OBJECT ENCODING`, `INFO`, `CONFIG GET databases` and, with
`REDIS_ENABLE_SENSITIVE_TOOLS=true`, `MGET`.

Kafka: the connector reads cluster metadata, lists and describes consumer groups, lists offsets, and
fetches the committed offsets of the group passed to the lag endpoint. It does not produce, consume
or commit, and it asks brokers not to create topics that it looks up.

## Kubernetes example

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: ilert-mcp-connector
stringData:
  AUTH_TOKEN: replace-with-a-long-random-token
  POSTGRES_PASSWORD: change-me
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: ilert-mcp-connector
spec:
  replicas: 1
  selector:
    matchLabels:
      app: ilert-mcp-connector
  template:
    metadata:
      labels:
        app: ilert-mcp-connector
    spec:
      securityContext:
        runAsNonRoot: true
      containers:
        - name: ilert-mcp-connector
          image: ghcr.io/ilert/ilert-mcp-connector:0.1.0
          ports:
            - containerPort: 8383
          env:
            - name: LOG_FORMAT
              value: json
            - name: POSTGRES_ENABLED
              value: "true"
            - name: POSTGRES_HOST
              value: postgres.internal.example.com
            - name: POSTGRES_USER
              value: mcp_connector
            - name: POSTGRES_DATABASE
              value: app
            - name: POSTGRES_SSLMODE
              value: require
          envFrom:
            - secretRef:
                name: ilert-mcp-connector
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop: ["ALL"]
          livenessProbe:
            httpGet:
              path: /health
              port: 8383
          readinessProbe:
            httpGet:
              path: /health
              port: 8383
---
apiVersion: v1
kind: Service
metadata:
  name: ilert-mcp-connector
spec:
  selector:
    app: ilert-mcp-connector
  ports:
    - port: 8383
      targetPort: 8383
```

The probes use `/health` because `/ready` needs the token and connects to every enabled system on
each call.

The image runs as the unprivileged user `10001:10001` and writes no files, so a read-only root file
system works. Files you mount, such as Kafka client certificates or a PostgreSQL CA, must be readable
by that user.

## Versioning

Releases follow [semantic versioning](https://semver.org/) and are tagged `vMAJOR.MINOR.PATCH` in this
repository; see [Releases](https://github.com/iLert/ilert-mcp-connector/releases) for the changes in
each. Each release publishes `ghcr.io/ilert/ilert-mcp-connector` with these tags:

- `MAJOR.MINOR.PATCH`, for example `0.1.0` (note: no `v`),
- `MAJOR.MINOR`, which moves to the newest patch release of that minor version,
- `latest`, which moves to the newest release (pre-releases excluded).

Pin `MAJOR.MINOR.PATCH`, or a digest (`ghcr.io/ilert/ilert-mcp-connector@sha256:...`), in production.
Images are only built by the release workflow, after the tests pass, and carry a build provenance
attestation and an SBOM:

```sh
docker buildx imagetools inspect ghcr.io/ilert/ilert-mcp-connector:0.1.0 --format '{{ json .Provenance }}'
docker buildx imagetools inspect ghcr.io/ilert/ilert-mcp-connector:0.1.0 --format '{{ json .SBOM }}'
```

`GET /version` returns the version and commit of a running connector.

## Development

```sh
make build   # build the binary
make test    # go test -race ./...
make lint    # golangci-lint (configuration in .golangci.yml)
make run     # run locally with the environment of your shell
make help    # all targets
```

CI (`.github/workflows/ci.yml`) runs the build, `go vet`, the tests with the race detector,
golangci-lint, govulncheck and a Docker build with a smoke test on every pull request and on `master`.

To release, push a version tag from `master`:

```sh
git tag v0.1.0
git push origin v0.1.0
```

`.github/workflows/release.yml` then runs the same checks, builds and pushes the image, and creates
the GitHub release with generated notes.

## Support

- Bugs and feature requests: [GitHub issues](https://github.com/iLert/ilert-mcp-connector/issues).
- ilert customers: [support@ilert.com](mailto:support@ilert.com), see
  [contact options](https://docs.ilert.com/knowledge-base/contact).
- Security issues: see [SECURITY.md](SECURITY.md). Please do not open a public issue.

## License

Apache License 2.0, see [LICENSE](LICENSE).
