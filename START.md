# 오프라인 환경 시험 시작하기 (Linux 기준)

**1. 설치와 검증 (Linux 두 가지 방법)**  라이선스는 `docs/licenses.md`와 `licenses/`에 있다. 체크섬이 다르면 즉시 중단한다.

- **방법 A · `release/linux` 브랜치에서 받기 (사전 빌드 바이너리)**:
  배포 저장소의 `release/linux` 브랜치(`kl-linux-amd64`, `kl-linux-arm64`, `SHA256SUMS`, `docs/licenses.md`, `licenses/`, `START.md`, `RELEASE.md`)만 받은 뒤 `sha256sum -c SHA256SUMS`로 검증한다. `uname -m` 확인(`x86_64`→`kl-linux-amd64`, `aarch64`→`kl-linux-arm64`) 후 `chmod +x`를 주고 `kl`로 복사해 `PATH`에 둔다. 견본 A·설정은 `release/source`의 `samples/a/`, `templates/`, `config/`를 쓴다.
- **방법 B · Go로 오프라인 빌드 (`release/source` 또는 `src.tar.gz`)**:
  **필요 Go 버전: Go 1.24 이상** (`go.mod` 기준 `go 1.24`, 공식 배포 빌드·검증은 `go1.27.5`). 인터넷 없이 `release/source` 체크아웃 또는 `src.tar.gz`를 푼 폴더에서 실행한다:
  `CGO_ENABLED=0 GOPROXY=off GOTOOLCHAIN=local GOWORK=off go build -mod=vendor -trimpath -o kl ./cmd/kl`
- *(참고: 전체 꾸러미 `dist/`를 쓸 때는 `sha256sum -c SHA256SUMS`로 바이너리 4종과 `src.tar.gz` 5항목을 검증한다. macOS `shasum -a 256 -c SHA256SUMS`, Windows `Get-FileHash kl-*,src.tar.gz -Algorithm SHA256`.)*
- *(선택: `format: code` C/C++ 원문을 읽으려면 JSON 출력을 지원하는 Universal Ctags(`ctags`)가 `PATH`에 있어야 한다. 없으면 코드 파일만 `unsupported`로 보고되고 문서 처리는 그대로 동작한다.)*

**2. 로컬 모델 준비**  아래는 POSIX 셸 예다. 인터넷이 차단된 시험 계정에 OpenCode와 호환 제공자를 미리 설치한다. `config/kl.opencode-local.yaml`과 `config/opencode.local.json`의 모든 `<LOCAL_MODEL_NAME>`, `<LOCAL_LLM_HOST>`, `<PORT>`를 승인된 로컬 모델과 서버 값으로 바꾼다. 키를 파일에 쓰지 않는다. `permission`의 전체 거부와 `tools`의 전체 비활성화를 유지한다. 별도 플러그인·MCP·사용자 설정을 섞지 않는다. **실제 문서 사용 전에 합성 입력과 가짜 서버로 도구가 전달되거나 실행되지 않는지 호스트에서 확인한다.** 도구 설정만으로 OS 파일 접근이 격리되지는 않는다.

로컬 서버가 인증을 요구하면 셸에서만 `export KL_API_KEY=...`로 키를 설정한다. JSON에는 `{env:KL_API_KEY}` 참조를 그대로 둔다. OpenCode 1.19.6은 `--standalone`을 지정하면 즉시 실패한다. 지원 버전(v2.6.3에서 확인)에서 격리 서버를 쓸 때만 `task.command`의 `run` 뒤에 이 옵션을 추가한다.

```sh
export OPENCODE_CONFIG="$PWD/config/opencode.local.json"
export OPENCODE_DISABLE_MODELS_FETCH=true OPENCODE_DISABLE_AUTOUPDATE=true OPENCODE_DISABLE_DEFAULT_PLUGINS=true
cfg=config/kl.opencode-local.yaml
kl validate --config "$cfg"
```

**3. 견본 A 실행**  YAML의 경로는 설정 파일 기준이다. `task.scope: internal`은 확인 없이 실행하므로 로컬 전용으로 쓴다. `task.input_kb`는 지시서당 KiB 상한이다. 문맥이 작으면 줄이고 한 블록이 너무 크면 모델 용량 안에서 늘린 뒤 새 작업 폴더에 다시 만든다. `task.seconds`는 CLI 한 번당 초 단위 상한이다. `limits`의 `file_mb`, `unzip_mb`, `zip_ratio`, `zip_entries`, `seconds`, `memory_mb`는 각각 문서 크기, 해제 크기, 압축비, 항목 수, 읽기 시간, 메모리 상한이다. 필요한 양의 정수만 바꾸고 읽기부터 다시 시작한다. macOS 작업자는 시간 상한만 보장한다.

```sh
kl read --config "$cfg" --out read-out
kl task make --config "$cfg" --docs read-out/read --work task-out
# order-1.md와 누락 내역을 먼저 확인한다.
kl task run --config "$cfg" --docs read-out/read --work task-out
kl task check --config "$cfg" --docs read-out/read --work task-out
kl validate --config "$cfg" --docs read-out/read
kl summary --task task-out --read read-out --out summary.json
```

견본에는 손상 파일과 누락이 있어 종료 1이 가능하다. 보고서를 확인하고 2(설정 오류)나 3(실행 중단)이면 원인을 해결한다. 수동 시험은 run을 생략하고 작업별 `order-<n>.md`의 답을 같은 폴더의 `result-<n>.txt`에 넣고 check한다. 후보는 사람 검토 전까지 미검증이다.

**4. 결과 보관 원칙**  **사내 자료와 결과는 어떤 것도 외부로 내보내지 않는다.** `run`과 `check`는 `task-out/summary.json`을 로컬에 생성하며 `kl summary`로 같은 통계를 따로 저장할 수 있다. 원본·설정·읽기 결과·지시서·답·후보·보고서·`summary.json`과 OpenCode 기록은 모두 내부 환경에만 보관한다.
