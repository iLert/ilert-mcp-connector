<p align="center">
  <a href="https://www.ilert.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/iLert/ilert-mcp-connector/HEAD/.github/assets/ilert-logo-dark-mode.svg">
      <img alt="ilert" src="https://raw.githubusercontent.com/iLert/ilert-mcp-connector/HEAD/.github/assets/ilert-logo.svg" width="160">
    </picture>
  </a>
</p>

<h1 align="center">ilert MCP connector</h1>

<p align="center">
  Read-only access for ilert's AI agents to the Kafka, MySQL, PostgreSQL, ClickHouse and Redis in your own network.
</p>

<p align="center">
  <a href="https://github.com/iLert/ilert-mcp-connector/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/iLert/ilert-mcp-connector/actions/workflows/ci.yml/badge.svg?branch=master"></a>
  <a href="https://github.com/iLert/ilert-mcp-connector/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/iLert/ilert-mcp-connector?sort=semver"></a>
  <a href="https://github.com/iLert/ilert-mcp-connector/pkgs/container/ilert-mcp-connector"><img alt="Container image" src="https://img.shields.io/badge/image-ghcr.io-blue"></a>
  <a href="LICENSE"><img alt="License: Apache-2.0" src="https://img.shields.io/badge/license-Apache--2.0-blue"></a>
</p>

<p align="center">
  <a href="#quick-start">Quick start</a> ·
  <a href="#configuration">Configuration</a> ·
  <a href="#endpoints">Endpoints</a> ·
  <a href="https://docs.ilert.com/ai-and-agents/mcp/ilert-mcp-connector">ilert docs</a> ·
  <a href="CONTRIBUTING.md">Contributing</a>
</p>

---

The ilert MCP connector is a small service you run in your own network, next to systems that have no public endpoint. ilert's hosted MCP servers call it over HTTPS with a token when an AI agent investigates an incident, and it answers a fixed set of read-only questions as JSON: topics and consumer lag, databases, tables and columns, server metrics, running queries, replication state and Redis keys. Callers cannot send their own SQL or commands.

```mermaid
flowchart LR
  agent["ilert AI agent"] --> mcp["ilert-hosted MCP server"]
  mcp -- "HTTPS + token" --> proxy["Your load balancer or ingress"]
  subgraph net["Your network"]
    proxy --> connector["ilert MCP connector"]
    connector --> kafka["Kafka"]
    connector --> mysql["MySQL"]
    connector --> postgres["PostgreSQL"]
    connector --> clickhouse["ClickHouse"]
    connector --> redis["Redis"]
  end
```

## Features

- **Read-only by design**: a fixed set of endpoints, no SQL or commands from callers. Kafka lookups never create topics, and reading Redis values must be switched on explicitly.
- **One deployment for every system**: each system is off until you enable it, and only the endpoints of enabled systems exist.
- **Token authentication** on every endpoint that touches your systems.
- **Least privilege**: [database users](#database-users) with the minimum grants for each system.
- **Observable**: `/health` for probes, `/ready` with a check per system, and Prometheus metrics.
- **Hardened image**: runs as a non-root user, works with a read-only root filesystem, and is published with build provenance and an SBOM.

## Contents

- [Requirements](#requirements)
- [Install](#install) and [Quick start](#quick-start)
- [Security and network access](#security-and-network-access)
- [Endpoints](#endpoints)
- [Configuration](#configuration)
- [Database users](#database-users)
- [Kubernetes example](#kubernetes-example)
- [Versioning](#versioning)
- [Contributing](#contributing), [Support](#support), [License](#license)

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

[ilert's documentation](https://docs.ilert.com/ai-and-agents/mcp/ilert-mcp-connector) covers deploying the connector and links to the page of each system that ilert's agents support, which shows how to connect the connector to an agent. ilert's agents cannot use PostgreSQL yet.

## Security and network access

ilert's hosted MCP servers call the connector from the internet, so it must be reachable over a public HTTPS URL. The connector itself serves plain HTTP on `PORT`: put it behind a load balancer, ingress controller or reverse proxy that terminates TLS, and point the MCP server in ilert at that HTTPS URL.

- **Token**: every endpoint except `/health`, `/version` and `/metrics` requires the token in the `Authorization` header, as `Bearer <token>` or as the bare token. Requests without it, or with a different token, get `401`. ilert sends the token you enter as the secret value when you connect the MCP server to an agent.
- **Set `AUTH_TOKEN` in production**: without it, the connector generates a random 64-character hex token at startup and logs it at `warn` level. That token changes on every restart and anyone who can read the logs can use it, so set `AUTH_TOKEN` from a secret (for example `openssl rand -hex 32`) for anything other than a quick test.
- **Public endpoints**: `/health`, `/version` and `/metrics` need no token. They expose no data from your systems; restrict them at your proxy if that is not acceptable.
- **Least privilege**: connect with [database users](#database-users) that have only the grants the connector needs.
- **Client addresses in logs**: the logs show the address of the peer that connected, such as your load balancer. `X-Forwarded-For` is ignored, because any caller can set it.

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
| `GET /kafka/consumers/:group/lag` | yes | Committed offset, high watermark and lag of each partition the group has committed an offset for |
| `GET /mysql/databases` | yes | Databases |
| `GET /mysql/databases/:database/tables` | yes | Tables of a database |
| `GET /mysql/databases/:database/tables/:table` | yes | Columns (`DESCRIBE`) and table status |
| `GET /mysql/metrics` | yes | InnoDB and global status, global variables, process list, replication (replica status, or the binary log position of a primary), connections, lock waits, `SHOW ENGINE INNODB STATUS` and its latest detected deadlock (`deadlocks`) |
| `GET /postgres/databases` | yes | Databases |
| `GET /postgres/databases/:database/tables` | yes | Tables as `schema.table` |
| `GET /postgres/databases/:database/tables/:table` | yes | Columns and statistics; `:table` is `schema.table`, or a bare name in `public` |
| `GET /postgres/metrics` | yes | Sessions, per-database statistics, selected settings, replication, connections, locks and blocked queries, checkpoints, vacuum, long-running and idle-in-transaction sessions (`?session-threshold=<seconds>`, default 60) |
| `GET /clickhouse/databases` | yes | Databases |
| `GET /clickhouse/databases/:database/tables` | yes | Tables of a database |
| `GET /clickhouse/databases/:database/tables/:table` | yes | Columns and table info (engine, keys, and rows and bytes where ClickHouse reports them); `404` if the table does not exist |
| `GET /clickhouse/metrics` | yes | `system.metrics`, `system.events`, `system.asynchronous_metrics`, and replicas, processes, merges and mutations when there are any |
| `GET /redis/databases` | yes | Database numbers from `CONFIG GET databases`; if `CONFIG` is not allowed, `0` and the databases that hold keys (`INFO keyspace`) |
| `GET /redis/databases/:database/keys` | yes | One `SCAN` page; `?pattern=` (default `*`) and `?cursor=` (default `0`) |
| `GET /redis/databases/:database/keys/:key/info` | yes | Type, TTL in seconds (`0` if the key does not expire), size and encoding of a key (see below). A key that does not exist has the type `none` |
| `GET /redis/databases/:database/values` | yes | Values of up to 20 string keys, `?keys=["a","b"]` (JSON array), each cut at 1 KiB. Only with `REDIS_ENABLE_SENSITIVE_TOOLS=true`, otherwise `403` |
| `GET /redis/info` | yes | `INFO` as key-value pairs |
| `GET /redis/metrics` | yes | The `INFO` sections Server, Clients, Memory, Persistence, Stats, Replication, CPU and Keyspace |

- The endpoints of a system only exist when that system is enabled.
- For PostgreSQL, a `:database` other than `POSTGRES_DATABASE` gets its own short-lived connection, so the user
  needs `CONNECT` on that database. Database names in that path must match `[a-zA-Z0-9_-]+`.
- The `size` of a Redis key is its memory usage in bytes (`MEMORY USAGE`). If that command fails, it is the
  number of elements of a list, set, sorted set, hash or stream, and otherwise `0`.

## Configuration

All configuration is read from environment variables at startup. Boolean variables are enabled by
`true` or `1`; any other value disables them.

### Server

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `8383` | HTTP port, on all interfaces |
| `AUTH_TOKEN` | generated | Token for the protected endpoints. Set it in production (see below) |
| `LOG_LEVEL` | `info` | `trace`, `debug`, `info`, `warn`, `error`, `fatal`, `panic` or `disabled` (case-insensitive), or a level number (see below) |
| `LOG_FORMAT` | console | `json` writes JSON lines to stdout; anything else writes human-readable logs to stderr. This includes the Kafka client's own log lines |
| `GIN_MODE` | `release` | Mode of the Gin HTTP framework: `debug`, `release` or `test`, in lower case. `debug` adds Gin's debug output; other values stop the connector at startup |

- Without `AUTH_TOKEN`, a random token is generated and logged at `warn` level at startup, so with a `LOG_LEVEL`
  above `warn` it is not shown.
- zerolog's level numbers work in `LOG_LEVEL` too: `-1` (`trace`) to `5` (`panic`). `6` or higher silences all
  logs, and below `-1` acts as `trace`. Other values, including numbers outside `-128` to `127`, mean `info`.

### Kafka

| Variable | Default | Description |
| --- | --- | --- |
| `KAFKA_ENABLED` | `false` | Enables the `/kafka` endpoints |
| `KAFKA_BROKERS` | `localhost:9092` | Comma-separated bootstrap brokers |
| `KAFKA_CLIENT_ID` | `ilert-mcp-connector` | Kafka client ID |
| `KAFKA_AUTH_TYPE` | `none` | `none`, `PLAIN`, `SCRAM-SHA-256`, `SCRAM-SHA-512`, `SSL` or `SASL_SSL` (case-insensitive). With `KAFKA_USERNAME` and `KAFKA_PASSWORD` set and the auth type unset or `none`, `PLAIN` is used |
| `KAFKA_USERNAME` | | SASL username |
| `KAFKA_PASSWORD` | | SASL password |
| `KAFKA_SSL_CERT_LOCATION` | | Path to the client certificate (PEM) |
| `KAFKA_SSL_KEY_LOCATION` | | Path to the client private key (PEM) |
| `KAFKA_SSL_CA_LOCATION` | | Path to the CA certificate used to verify the brokers |
| `KAFKA_SSL_KEY_PASSWORD` | | Password of an encrypted client key |
| `KAFKA_SSL_INSECURE_SKIP_TLS` | `false` | Disables broker certificate verification. Not for production |
| `KAFKA_LOG_LEVEL` | `6` | Log level of the Kafka client (librdkafka), `0` (emergency) to `7` (debug); see below |

The Kafka client's log lines have the field `component` set to `librdkafka`. They are logged at:

- `error` for levels `0` to `3`, `warn` for `4`, and `info` for `5` and `6`;
- `debug` for `7`, so they appear only with `LOG_LEVEL` `debug` or `trace`. librdkafka writes debug lines only for
  the debug contexts set in its `debug` property, which the connector does not set.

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
| `REDIS_USERNAME` | | ACL user (Redis 6 or later); without it, the connector authenticates as the default user |
| `REDIS_PASSWORD` | | Password of that user |
| `REDIS_ENABLE_SENSITIVE_TOOLS` | `false` | Enables `GET /redis/databases/:database/values`, which returns stored values |

Connections to Redis are not encrypted; there is no TLS setting yet.

## Database users

Give the connector its own user with only the privileges below. It never needs to write, and except
where noted it never needs to read rows.

Some of what it reads contains the SQL text of other sessions, which can include literal values from your data:

- the process lists (`SHOW PROCESSLIST`, `pg_stat_activity`, `system.processes`),
- the InnoDB status with the latest deadlock (`SHOW ENGINE INNODB STATUS`),
- ClickHouse's `system.mutations`.

Without the privileges that show other sessions, the metrics endpoints show only the connector's own sessions, or
hide the SQL text of the others.

### PostgreSQL user

```sql
CREATE USER mcp_connector WITH PASSWORD 'change-me';
GRANT pg_read_all_stats, pg_read_all_settings TO mcp_connector;
GRANT CONNECT ON DATABASE app TO mcp_connector;
```

- `pg_read_all_stats` shows all sessions and their query text in `pg_stat_activity`, and the replication and
  statistics views.
- `pg_read_all_settings` shows settings such as `data_directory`.
- `pg_monitor` contains both and works too, but also grants `pg_stat_scan_tables`, which the connector does not
  need.
- Columns are read from the system catalogs, so the user needs no privileges on your tables. This needs
  PostgreSQL 12 or later; on older versions, the columns of a table cannot be read.
- Grant `CONNECT` on every database you want to reach through `:database` (`PUBLIC` has it unless you revoked it).

### MySQL user

```sql
CREATE USER 'mcp_connector'@'%' IDENTIFIED BY 'change-me';
-- All database names, process list, InnoDB status, replication status (global privileges).
GRANT PROCESS, REPLICATION CLIENT, SHOW DATABASES ON *.* TO 'mcp_connector'@'%';
-- Table names, without access to rows.
GRANT SHOW VIEW ON `app`.* TO 'mcp_connector'@'%';
-- Optional: the columns of a table, without access to its rows. DESCRIBE needs a privilege on the
-- table itself.
-- GRANT REFERENCES ON `app`.`orders` TO 'mcp_connector'@'%';
```

`GET /mysql/databases/:database/tables/:table` returns an error for a table without such a grant. On a
whole database, only `SELECT` makes `DESCRIBE` work, and it also allows reading rows.

### ClickHouse user

```sql
CREATE USER mcp_connector IDENTIFIED BY 'change-me';
GRANT SHOW ON *.* TO mcp_connector;
GRANT SELECT ON system.databases TO mcp_connector;
GRANT SELECT ON system.tables TO mcp_connector;
GRANT SELECT ON system.columns TO mcp_connector;
GRANT SELECT ON system.metrics TO mcp_connector;
GRANT SELECT ON system.events TO mcp_connector;
GRANT SELECT ON system.asynchronous_metrics TO mcp_connector;
GRANT SELECT ON system.replicas TO mcp_connector;
GRANT SELECT ON system.processes TO mcp_connector;
GRANT SELECT ON system.merges TO mcp_connector;
GRANT SELECT ON system.mutations TO mcp_connector;
```

The connector only reads these `system` tables. `SHOW` makes databases and tables visible without
access to their rows. Do not grant `SELECT ON system.*` instead: it includes `system.query_log`, the SQL
text of past queries of all users.

### Redis and Kafka permissions

**Redis**: the connector runs `PING`, `SELECT`, `SCAN`, `TYPE`, `TTL`, `LLEN`, `SCARD`, `ZCARD`, `HLEN`,
`XLEN`, `MEMORY USAGE`, `OBJECT ENCODING`, `INFO` and, with `REDIS_ENABLE_SENSITIVE_TOOLS=true`, `MGET`.
On Redis 6 or later, give it its own ACL user with only these commands, plus `+mget` for reading
values, and set `REDIS_USERNAME` and `REDIS_PASSWORD`:

```text
ACL SETUSER mcp_connector on >change-me ~* -@all +ping +select +scan +type +ttl +llen +scard +zcard +hlen +xlen +memory|usage +object|encoding +info
```

`ACL SETUSER` lasts until Redis restarts, so also add the user to your ACL file or `redis.conf`.

The connector also tries `CONFIG GET databases` to list all databases, and lists database `0` and the
databases that hold keys when `CONFIG` is not allowed; Redis records each denied `CONFIG GET` in
`ACL LOG`. Do not allow `+config|get` for this: it returns every setting, including passwords.

**Kafka**: the connector reads cluster metadata, lists and describes consumer groups, lists offsets, and
fetches the committed offsets of the group passed to the lag endpoint. It does not produce, consume
or commit, and it asks brokers not to create topics that it looks up. With ACLs, the principal needs
only `Describe` on the topics and consumer groups, without `Read`, `Write` or `Create`:

```sh
kafka-acls.sh --bootstrap-server <broker> --command-config <admin.properties> \
  --add --allow-principal User:mcp_connector \
  --operation Describe --topic '*' --group '*'
```

With `Describe` on only some topics and groups:

- the topic and group lists leave out the ones the principal cannot describe;
- a topic it cannot describe is reported as not found (`404`);
- for a group it cannot describe, `/kafka/consumers/:group` returns `500` with the authorization error, and
  `/kafka/consumers/:group/lag` returns `500` with `Local: Timed out` after 10 seconds, as it does for a group
  that does not exist.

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
      automountServiceAccountToken: false
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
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
          resources:
            requests:
              cpu: 50m
              memory: 64Mi
            limits:
              memory: 256Mi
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
each call. Expose the Service through an Ingress or load balancer with a TLS certificate, as described in
[Security and network access](#security-and-network-access).

The pod settings meet the Kubernetes `restricted` Pod Security Standard. The image runs as the
unprivileged user `10001:10001` and writes no files, so a read-only root file system works. Files you
mount, such as Kafka client certificates or a PostgreSQL CA, must be readable by that user.

## Versioning

Releases follow [semantic versioning](https://semver.org/) and are tagged `vMAJOR.MINOR.PATCH` in this
repository; see [Releases](https://github.com/iLert/ilert-mcp-connector/releases) for the changes in
each. Each release publishes `ghcr.io/ilert/ilert-mcp-connector` with these tags:

- `MAJOR.MINOR.PATCH`, for example `0.1.0` (note: no `v`),
- `MAJOR.MINOR`, which moves to the highest patch release of that minor version,
- `latest`, which moves to the highest release (pre-releases excluded).

Pin `MAJOR.MINOR.PATCH`, or a digest (`ghcr.io/ilert/ilert-mcp-connector@sha256:...`), in production.
Images are only built by the release workflow, after the tests pass, and carry a build provenance
attestation and an SBOM:

```sh
docker buildx imagetools inspect ghcr.io/ilert/ilert-mcp-connector:0.1.0 --format '{{ json .Provenance }}'
docker buildx imagetools inspect ghcr.io/ilert/ilert-mcp-connector:0.1.0 --format '{{ json .SBOM }}'
```

`GET /version` returns the version and commit of a running connector.

## Contributing

Bug reports, feature requests and pull requests are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for how to build, test and run the connector locally, and the [Code of Conduct](CODE_OF_CONDUCT.md).

## Support

- **Bugs and feature requests**: [GitHub issues](https://github.com/iLert/ilert-mcp-connector/issues/new/choose).
- **ilert customers**: [support@ilert.com](mailto:support@ilert.com), see [contact options](https://docs.ilert.com/knowledge-base/contact).
- **Security vulnerabilities**: please report them privately, as described in [SECURITY.md](SECURITY.md).

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
