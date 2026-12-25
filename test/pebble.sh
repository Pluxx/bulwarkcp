#!/usr/bin/env bash
# Tests the ACME client against Pebble, Let's Encrypt's test server: bin/dev test/pebble.sh
set -euo pipefail
version=v2.10.3
module=github.com/letsencrypt/pebble/v2
bin=$(go env GOPATH)/bin
[[ -x $bin/pebble && -x $bin/pebble-challtestsrv ]] || go install "$module/cmd/pebble@$version" "$module/cmd/pebble-challtestsrv@$version"
source=$(go env GOMODCACHE)/github.com/letsencrypt/pebble/v2@$version
logs=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$logs"' EXIT

"$bin/pebble-challtestsrv" -defaultIPv4 127.0.0.1 -defaultIPv6 "" -http01 "" -https01 "" -tlsalpn01 "" -doh "" >"$logs/dns" 2>&1 &
(cd "$source" && PEBBLE_VA_NOSLEEP=1 PEBBLE_WFE_NONCEREJECT=0 exec "$bin/pebble" -config test/config/pebble-config.json -dnsserver 127.0.0.1:8053) >"$logs/pebble" 2>&1 &
export LEGO_CA_CERTIFICATES=$source/test/certs/pebble.minica.pem
export BULWARKCP_ACME_DIRECTORY=https://localhost:14000/dir BULWARKCP_PEBBLE=1
for _ in {1..50}; do
    curl --silent --fail --cacert "$LEGO_CA_CERTIFICATES" "$BULWARKCP_ACME_DIRECTORY" >/dev/null && break
    sleep 0.1
done
go test -count=1 -run TestPebble ./internal/acme/issuer || { tail -n 30 "$logs"/*; exit 1; }
