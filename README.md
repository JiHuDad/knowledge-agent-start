# kl

`kl`는 문서와 저장소에서 원문을 구조화해 읽고, 오프라인 규칙과 로컬 AI CLI 지시서를 통해 근거 기반 지식 항목을 추출·검증하는 Go CLI 도구입니다.

## 빠른 시작 (오프라인 Go 빌드)

필요 Go 버전: **Go 1.24 이상** (`go.mod` 기준 `go 1.24`, 공식 배포 빌드/검증 `go1.27.5`)

```sh
CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off go build -mod=vendor -trimpath -o kl ./cmd/kl
go vet -mod=vendor ./...
go test -mod=vendor -count=1 ./...
```

- Linux 설치 및 오프라인 시험 시작 안내: [docs/onsite.md](docs/onsite.md)
- 알려진 제한사항 및 비차단 동작: [docs/known-issues.md](docs/known-issues.md)
- 서드파티 의존성 라이선스: [docs/licenses.md](docs/licenses.md), [licenses/](licenses/)
