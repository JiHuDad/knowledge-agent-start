# 서드파티 의존성 라이선스 (Third-Party Licenses)

이 문서는 `vendor/`에 포함된 모든 외부 Go 모듈의 버전, 라이선스, 근거 파일을 기록한다.

| 모듈 | 버전 | 라이선스 | 근거 파일 | 용도 |
|---|---|---|---|---|
| `go.yaml.in/yaml/v3` | `v3.0.6` | MIT (libyaml 이식 파일) / Apache-2.0 (나머지 파일) | `vendor/go.yaml.in/yaml/v3/LICENSE` | `internal/validate` YAML 1.2 AST(`yaml.Node`) 파싱 |
| `golang.org/x/text` | `v0.28.0` | BSD-3-Clause | `vendor/golang.org/x/text/LICENSE` | 유니코드 정규화(`unicode/norm`, `transform`), C/C++ 원본의 CP949 디코딩(`encoding/korean`) |
| `github.com/yuin/goldmark` | `v1.8.8` | MIT | `vendor/github.com/yuin/goldmark/LICENSE` | `internal/ingest/markdown` Markdown(CommonMark·GFM·각주) 파싱 |

## 참고 규칙

- [Gitleaks 탐지 규칙](https://github.com/gitleaks/gitleaks/tree/master/cmd/generate/config/rules) ([MIT License](https://github.com/gitleaks/gitleaks/blob/master/LICENSE))의 비밀값 대입, 개인 키, URL 자격증명, Slack 토큰, Google API 키, JWT 형식을 참고했다. `internal/mask/mask.go`의 정규식은 한글 키와 짧은 합성 견본도 처리하도록 Go 표준 라이브러리로 오프라인에서 작성했다. Gitleaks 코드나 실행 파일은 포함하지 않는다.
