#!/usr/bin/env bash
# Offline E2E: verify the public layout, independent checksums and an extracted build.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kl-pack-test.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
(
    cd dist
    shasum -a 256 -c SHA256SUMS
    test "$(wc -l < SHA256SUMS)" -eq 5
    for f in kl-windows-amd64.exe kl-linux-amd64 kl-linux-arm64 kl-darwin-arm64 src.tar.gz; do
        test -s "$f"
        grep -Fqx "$(shasum -a 256 "$f")" SHA256SUMS
    done
    for f in kl-*; do
        target=${f#kl-}
        arch=${target#*-}
        go version -m "$f" > "$tmp/build-info"
        grep -Fq "GOOS=${target%%-*}" "$tmp/build-info"
        grep -Fq "GOARCH=${arch%.exe}" "$tmp/build-info"
        grep -Fq 'CGO_ENABLED=0' "$tmp/build-info"
    done
    tar -xzf src.tar.gz -C "$tmp"
)
cmp docs/onsite.md dist/START.md
cmp docs/licenses.md dist/docs/licenses.md
for f in config/kl.opencode-local.yaml config/opencode.local.json samples/a/kl.yaml templates/default/task-extract.md; do
    cmp "$f" "dist/$f"
done
git ls-files -z -- samples/a templates/default | while IFS= read -r -d '' f; do cmp "$f" "dist/$f"; done
git ls-files -z -- 'vendor/**/LICENSE*' 'vendor/**/NOTICE*' 'vendor/**/PATENTS*' |
    while IFS= read -r -d '' f; do cmp "$f" "dist/licenses/$f"; done
test -s "$tmp/vendor/modules.txt"
(cd "$tmp" && go build -mod=vendor -trimpath -o kl ./cmd/kl && ./kl validate --config config/kl.opencode-local.yaml)
