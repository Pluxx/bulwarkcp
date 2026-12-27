# BulwarkCP builds a Go app with this file when the repository has none of its own. Lines with "BCP:" become errors of the panel.
FROM golang:1.27.5-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
ARG BCP_PACKAGE=
ENV GOTOOLCHAIN=auto GOFLAGS=-buildvcs=false GOTELEMETRY=off
WORKDIR /src
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build <<'SH'
set -eu
[ -f go.mod ] || { echo "BCP: no go.mod"; exit 1; }
package=$BCP_PACKAGE
if [ -z "$package" ]; then
    programs=$(go list -f '{{if eq .Name "main"}}{{.Dir}}{{end}}' ./...)
    programs=$(printf '%s\n' "$programs" | sed '/^$/d; s|^/src|.|')
    case $(printf '%s' "$programs" | grep -c .) in
        0) echo "BCP: no program"; exit 1 ;;
        1) package=$programs ;;
        *) if printf '%s\n' "$programs" | grep -qx '\.'; then package=.; else echo "BCP: several programs:" $programs; exit 1; fi ;;
    esac
fi
[ "$(go list -f '{{.Name}}' -- "$package")" = main ] || { echo "BCP: no program"; exit 1; }
export CGO_ENABLED=1
cgo=$(go list -deps -f '{{if and .CgoFiles (not .Standard)}}{{.ImportPath}}{{end}}' -- "$package")
if [ -n "$cgo" ]; then
    echo "With C code from:" $cgo
    go build -trimpath -tags netgo,osusergo -ldflags '-s -w -linkmode external -extldflags "-static"' -o /out/app -- "$package"
else
    CGO_ENABLED=0 go build -trimpath -ldflags '-s -w' -o /out/app -- "$package"
fi
mkdir -p /out/etc/ssl/certs /out/usr/share /data
cp /etc/ssl/certs/ca-certificates.crt /out/etc/ssl/certs/
cp /usr/local/go/lib/time/zoneinfo.zip /out/usr/share/
echo 'app:x:65532:65532::/:/sbin/nologin' >/out/etc/passwd
echo 'app:x:65532:' >/out/etc/group
SH

FROM scratch
COPY --from=build /out/ /
COPY --from=build --chown=65532:65532 /data /data
ENV ZONEINFO=/usr/share/zoneinfo.zip
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/app"]
