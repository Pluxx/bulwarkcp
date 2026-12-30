# Build toolchain only. BulwarkCP itself runs in the VMs (bin/vm), never in here.
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS tools
ENV GOBIN=/out GOTOOLCHAIN=local
RUN go install github.com/go-task/task/v3/cmd/task@v3.55.0 \
 && go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
 && go install golang.org/x/vuln/cmd/govulncheck@v1.11.0 \
 && go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 \
 && go install github.com/pressly/goose/v3/cmd/goose@v3.30.2 \
 && go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 \
 && go install github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.49.2
RUN go install github.com/zricethezav/gitleaks/v8@v8.30.1

FROM node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS node
RUN cd /tmp && npm pack --silent pnpm@12.30.1 && echo "a9b3e7fecaed8b0948da2739d81946ad9b01576b615970eef267e3e7f6432104  pnpm-12.30.1.tgz" | sha256sum -c && npm install -g ./pnpm-12.30.1.tgz

FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50
COPY --from=tools /out/ /usr/local/bin/
COPY --from=node /usr/local/bin/ /usr/local/bin/
COPY --from=node /usr/local/lib/node_modules/ /usr/local/lib/node_modules/
# apt-ftparchive for packaging/repo/build
RUN apt-get update -q && apt-get install -y -q --no-install-recommends apt-utils && rm -rf /var/lib/apt/lists/*
# World-writable because the container runs with the host user's UID.
RUN install -d -m 1777 /cache
ENV HOME=/cache GOPATH=/cache/go GOCACHE=/cache/go-build GOTOOLCHAIN=local
WORKDIR /work
