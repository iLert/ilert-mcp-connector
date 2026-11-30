# Builder and runtime use the same Debian release (trixie). The binary is built
# with cgo (confluent-kafka-go links its bundled librdkafka) and therefore links
# glibc dynamically, so the runtime glibc must not be older than the builder's.
FROM golang:1.27.4-trixie@sha256:430985542100b871e108ccc00e8dcc5eef08ca14ee5825e98ebf563d8ffec4ee AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=unknown

RUN CGO_ENABLED=1 go build -trimpath \
    -ldflags "-X main.Version=${VERSION} -X main.Commit=${COMMIT}" \
    -o /out/ilert-mcp-connector .

FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0

# apt-get upgrade installs the security updates published since the base image was built.
RUN apt-get update \
    && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 ilert \
    && useradd --system --uid 10001 --gid 10001 --home-dir /nonexistent --no-create-home \
        --shell /usr/sbin/nologin ilert

WORKDIR /app

COPY --from=builder /out/ilert-mcp-connector /app/ilert-mcp-connector

USER 10001:10001

EXPOSE 8383

CMD ["/app/ilert-mcp-connector"]
