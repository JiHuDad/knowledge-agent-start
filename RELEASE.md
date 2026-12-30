# release/linux

- Source branch: `release/source`
- Source commit: `40d641b2208648272a1b368217e47d7dd94084c6` (`40d641b`)
- Go toolchain: `go version go1.27.5 darwin/arm64` (`go.mod` `go 1.24`)
- Build flags: `CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off go build -mod=vendor -trimpath -buildvcs=false ./cmd/kl`

## Included files
- `kl-linux-amd64`
- `kl-linux-arm64`
- `SHA256SUMS`
- `docs/licenses.md`, `licenses/`
- `START.md`
