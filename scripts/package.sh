#!/bin/sh
set -eu
: "${VERSION:?VERSION is required}"
if ! printf '%s\n' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$' || [ "$(printf '%s' "$VERSION" | wc -l)" -ne 0 ]; then
  echo 'Use a version such as v0.4.0 or v0.4.0-rc.1.' >&2
  exit 1
fi
mkdir -p dist
stage=$(mktemp -d dist/.package.XXXXXX)
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
for arch in amd64 arm64; do
  package="snapnotify_${VERSION#v}_linux_$arch"
  mkdir -p "$stage/$package/sounds"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -buildvcs=false -trimpath \
    -ldflags="-s -w -X main.version=$VERSION" -o "$stage/$package/snapnotify" .
  cp LICENSE README.md THIRD_PARTY.md THIRD_PARTY_NOTICES.txt config.example.yaml snapserver.stream.conf compose.yaml "$stage/$package/"
  tar -C "$stage" -czf "$stage/$package.tar.gz" "$package"
done
(cd "$stage" && sha256sum ./*.tar.gz > checksums.txt)
for arch in amd64 arm64; do
  package="snapnotify_${VERSION#v}_linux_$arch"
  mv "$stage/$package.tar.gz" dist/
done
mv "$stage/checksums.txt" dist/
