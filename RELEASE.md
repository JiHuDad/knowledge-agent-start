# release/linux

- Source branch: `release/source`
- Source commit: `c14160ac9e16f75be1a1d04c24a76a3d1d003d52` (`c14160a`)
- Go toolchain: `go version go1.27.5 darwin/arm64` (`go.mod` `go 1.24`)
- Build flags: `CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off go build -mod=vendor -trimpath -buildvcs=false ./cmd/kl`

## Included files
- `kl-linux-amd64`
- `kl-linux-arm64`
- `SHA256SUMS`
- `docs/licenses.md`, `licenses/`
- `START.md`
