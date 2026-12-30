#!/usr/bin/env bash
# Run from the checkout. Package tracked fixtures only, never a local trial's output.
set -euo pipefail
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off COPYFILE_DISABLE=1
if [[ -L dist || -e dist && ! -d dist ]]; then
    echo 'dist 경로가 일반 폴더가 아닙니다.' >&2
    exit 1
fi

# Use exactly the same source tree for the four binaries and the offline archive.
tmp=$(mktemp -d "${TMPDIR:-/tmp}/kl-pack.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
src="$tmp/src"
out="$tmp/dist"
mkdir -p "$src" "$out/licenses" "$out/docs"
git ls-files -z -- go.mod go.sum cmd internal vendor samples/a templates/default docs/licenses.md > "$tmp/files"
git ls-files --others --exclude-standard -z -- cmd/kl/summary.go cmd/kl/trial_test.go internal/task/statistics.go \
    cmd/kl/signal_unix.go cmd/kl/signal_windows.go >> "$tmp/files"
printf '%s\0' config/kl.opencode-local.yaml config/opencode.local.json docs/onsite.md >> "$tmp/files"
tar -cf - --null -T "$tmp/files" | tar -xf - -C "$src"
tar -czf "$out/src.tar.gz" -C "$src" go.mod go.sum cmd internal vendor samples templates config docs
cp -R "$src"/{samples,templates,config} "$out/"
cp "$src/docs/licenses.md" "$out/docs/"
cp "$src/docs/onsite.md" "$out/START.md"
(
    cd "$src"
    find vendor -type f \( -iname 'license*' -o -iname 'notice*' -o -iname 'copying*' -o -iname 'patents*' \) -print0 |
        tar -cf - --null -T -
) | tar -xf - -C "$out/licenses"

bins=(kl-windows-amd64.exe kl-linux-amd64 kl-linux-arm64 kl-darwin-arm64)
for file in "${bins[@]}"; do
    target=${file#kl-}
    arch=${target#*-}
    (cd "$src" && GOOS=${target%%-*} GOARCH=${arch%.exe} go build -mod=vendor -trimpath -buildvcs=false -o "$out/$file" ./cmd/kl)
done
(cd "$out" && shasum -a 256 "${bins[@]}" src.tar.gz > SHA256SUMS)
# Rebuild in place only if the shipped examples and documentation are untouched.
if [[ -d dist && -n "$(ls -A dist)" ]]; then
    if [[ -n "$(find dist -type l -print -quit)" ]] ||
       ! diff -qr -x 'kl-windows-amd64.exe' -x 'kl-linux-amd64' -x 'kl-linux-arm64' -x 'kl-darwin-arm64' -x src.tar.gz -x SHA256SUMS dist "$out"; then
        echo '기존 시험 자료가 다릅니다. dist를 별도로 보관한 뒤 다시 실행하세요.' >&2
        exit 1
    fi
    for f in "${bins[@]}" src.tar.gz SHA256SUMS; do
        test ! -d "dist/$f"
        mv "$out/$f" "dist/$f"
    done
else
    mkdir -p dist
    cp -R "$out/." dist/
fi
bash scripts/test_package_dist.sh
