#!/bin/sh
# Verify the actual release archives, not just a separate build.
set -eu
: "${VERSION:?VERSION is required}"
(cd dist && sha256sum -c checksums.txt)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
for arch in amd64 arm64; do
  package="snapnotify_${VERSION#v}_linux_$arch"
  tar -xzf "dist/$package.tar.gz" -C "$stage"
  for file in snapnotify LICENSE README.md THIRD_PARTY.md THIRD_PARTY_NOTICES.txt config.example.yaml snapserver.stream.conf compose.yaml; do
    test -f "$stage/$package/$file"
  done
  test -x "$stage/$package/snapnotify"
  test -d "$stage/$package/sounds"
done
# CI runs on amd64; native arm64 verification is also supported.
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) exit 0 ;;
esac
test "$("$stage/snapnotify_${VERSION#v}_linux_$arch/snapnotify" -version)" = "$VERSION"
python3 scripts/release-smoke.py "$stage/snapnotify_${VERSION#v}_linux_$arch/snapnotify" "$VERSION"
