# Build toolchain only. BulwarkCP itself runs in the VMs (bin/vm), never in here.
FROM golang:1.27.5-trixie AS tools
ENV GOBIN=/out GOTOOLCHAIN=local
RUN go install github.com/go-task/task/v3/cmd/task@v3.55.0 \
 && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
 && go install golang.org/x/vuln/cmd/govulncheck@v1.11.0 \
 && go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 \
 && go install github.com/pressly/goose/v3/cmd/goose@v3.30.2 \
 && go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 \
 && go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2

FROM node:26.15.1-trixie-slim AS node
RUN npm install -g pnpm@12.30.1

FROM golang:1.27.5-trixie
COPY --from=tools /out/ /usr/local/bin/
COPY --from=node /usr/local/bin/ /usr/local/bin/
COPY --from=node /usr/local/lib/node_modules/ /usr/local/lib/node_modules/
# apt-ftparchive for packaging/repo/build
RUN apt-get update -q && apt-get install -y -q --no-install-recommends apt-utils && rm -rf /var/lib/apt/lists/*
# World-writable because the container runs with the host user's UID.
RUN install -d -m 1777 /cache
ENV HOME=/cache GOPATH=/cache/go GOCACHE=/cache/go-build GOTOOLCHAIN=local
WORKDIR /work
