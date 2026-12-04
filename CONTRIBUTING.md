# Contributing to the ilert MCP connector

Thank you for helping improve the ilert MCP connector. This guide explains how to report problems, propose changes and get a pull request merged.

Everyone taking part is expected to follow our [Code of Conduct](CODE_OF_CONDUCT.md).

## Questions and support

For questions about your ilert account or the ilert platform, contact [ilert support](https://docs.ilert.com/knowledge-base/contact). GitHub issues are for bugs and feature requests in this repository.

## Reporting bugs and requesting features

[Open an issue](https://github.com/iLert/ilert-mcp-connector/issues/new/choose) and pick the bug report or feature request template. A good bug report names the connector version, the affected systems and their versions, the request you sent, and includes the connector logs with tokens and passwords removed.

Do not report security vulnerabilities in issues. Follow the [security policy](SECURITY.md) instead.

## Development

### Prerequisites

- Go 1.27.4 or later, with cgo and a C compiler (the Kafka client links librdkafka)
- [golangci-lint](https://golangci-lint.run/docs/welcome/install/) v2 (CI uses v2.15.0)
- Docker, to build the image and to run databases for local testing

### Build, test and lint

These are the checks CI runs on every pull request:

```sh
go mod verify
go mod tidy -diff  # go.mod and go.sum are tidy
make build         # build ./ilert-mcp-connector
go vet ./...
make test          # unit tests with the race detector
make lint          # golangci-lint
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
make docker-build  # local container image ilert-mcp-connector:dev
```

CI also starts the image and checks its user and the `/health`, `/version` and `/ready` endpoints.

The unit tests need no databases.

### Run the connector locally

Start the systems you work on in Docker, then run the connector against them. For example, with PostgreSQL:

```sh
docker run -d --name pg -p 5432:5432 -e POSTGRES_PASSWORD=postgres postgres:16
AUTH_TOKEN=dev-token POSTGRES_ENABLED=true POSTGRES_PASSWORD=postgres make run

curl -H "Authorization: Bearer dev-token" http://localhost:8383/postgres/databases
```

### Project layout

| Path | Contents |
| --- | --- |
| `main.go` | HTTP server and routes |
| `config.go` | Configuration from environment variables |
| `auth.go` | Bearer token authentication |
| `kafka.go`, `mysql.go`, `postgres.go`, `clickhouse.go`, `redis.go` | One handler per system |
| `identifiers.go` | Validation of database and table names |
| `*_test.go` | Unit tests |

## Pull requests

1. Fork the repository and create a branch from `master`.
2. Keep each pull request to one topic. Add or update tests for behavior changes, and update the README when configuration, endpoints or behavior change.
3. The connector gives ilert read access to customer systems: new endpoints must stay read-only, use bound parameters or validated identifiers in queries, and must not log credentials or data values.
4. Write commit subjects in the imperative mood with a [Conventional Commits](https://www.conventionalcommits.org) type, for example `fix(kafka): do not create topics on describe`.
5. Make sure `make test` and `make lint` pass, then open the pull request and fill in the template.

A maintainer reviews every pull request and merges it only after CI has passed.

## Releases

Maintainers release by pushing a `vX.Y.Z` tag on `master`, one tag per push (GitHub starts no workflow for tags when more than three are pushed at once). The release workflow runs CI, publishes the image `ghcr.io/ilert/ilert-mcp-connector` with provenance and an SBOM, and creates the GitHub release with notes generated from the merged pull requests. Releases publish one at a time. `latest`, the `MAJOR.MINOR` tag and GitHub's latest release go to a release only if its tag is the highest `vX.Y.Z` tag (of its minor version, for `MAJOR.MINOR`) right before it publishes. A tag counts whether or not its release succeeded: delete the tag of a release that failed and will not be retried, or lower releases after it do not get these tags. To stop a release, cancel its run before you delete the tag: a run whose tag was deleted still publishes.

If only creating the GitHub release failed, use **Re-run failed jobs**: the image is not built again. A re-run of the publish job stops at its check when the version is already in GHCR, for example after the job failed once the image was pushed. Then add any missing image tag with `docker buildx imagetools create --tag ghcr.io/ilert/ilert-mcp-connector:<missing tag> ghcr.io/ilert/ilert-mcp-connector:<version>`, where `<version>` is the tag without the `v`, and create the GitHub release with `gh release create <tag> --verify-tag --generate-notes --title <tag>`, adding `--latest=false` unless it is the highest release and `--prerelease` for a pre-release. The publish job logs which image tags it sets (`latest=…, MAJOR.MINOR=…`), and `imagetools create` needs a `docker login ghcr.io` with a token that can write packages. Do the same when the run is too old to re-run: GitHub allows re-runs for 30 days after the run.

## License

Contributions are licensed under the project's license, the [Apache License 2.0](LICENSE).
