# 견본 A `trace` 규칙 기반 기대값 (T197 개정)

이 디렉터리는 `plan/design/2-trace.md`(개정본 3·5·6절)와 `samples/a/src/`, `samples/a/expected/read/{code,docs,wiki}/`, `samples/a/expected/items/`, `samples/a/kl.yaml`만을 직접 대조해 작성한 **규칙 기반 `trace` 기대값**이다.

> 기존 `samples/a/expected/trace/` 아래의 옛 참고 파일은 보존하고, 규칙 기반 기대값은 `samples/a/expected/trace/rules/`에 분리해 기록한다.

## 1. 범위 한정

- **포함**:
  1. **`[언급과 관계]` (`mentions.yaml`, `links.yaml`)**:
     - 원문·코드 블록에 나온 모든 `kinds` ID와 `ref_patterns` 조직 ID를 `mentions.yaml`에 기록한다.
     - `fact` 관계는 (a) `code_function` 앞 붙은 주석의 줄 맨 앞에 `link_markers`(`Implements:` / `Verifies:` / `Satisfies:`) 표시와 ID가 있고 `links` 방향이 유일하게 맞을 때, 또는 (b) 사람이 `accept` 했을 때뿐이다.
     - 현행 `samples/a/src/`의 `pump_controller.cpp`(`checkPressure(double bar)`)와 `pump_controller_test.cpp`(`testOverpressureStopsPump()`)는 주석이 `// REQ-PUMP-007`뿐이므로 **`fact` 연결은 0건**, 둘 다 **`hypothesis` 후보**로 `links.yaml`에 기록한다.
     - 떨어진 주석(`code_comment`), 함수 본문 `{...}` 내부 주석, 문자열 리터럴, 일반 문장 속 ID는 연결을 만들지 않고 언급(`mentions`)으로만 남긴다.
  2. **`[원문 기준]` (`mentions.yaml`, `mismatches.yaml`)**:
     - `samples/a/expected/read/{code,docs,wiki}/*.json`의 비비밀 블록 전체(인용되지 않은 문단·표 행·코드 블록 포함)와 `samples/a/expected/items/*.md` 본문(`body`)을 전수 대조한다.
     - 존재하지 않는 `kinds` ID(`// REQ-PUMP-999`)는 `mentions`와 `rule:R3` `broken_reference`(`fact`)에 모두 기록한다.
  3. **`rule:R7` 누락/근거 없음 (`mismatches.yaml`)**:
     - `hypothesis` 후보만 있을 때는 누락을 없애지 않고 `coverage: candidate`("후보 있음, 확인 필요")로 남긴다.
     - `REQ-PUMP-007`의 `missing_implementation` / `missing_verification`, `checkPressure(double bar)`의 `unsupported_code`가 `coverage: candidate`로 남는다.
  4. **사람 확인 시나리오 (`decisions.yaml`, `[N2]`)**:
     - `LNK-` `accept` 시 `hypothesis` → `fact` 승격 및 관련 `missing_*` / `unsupported_*` 해소
     - `LNK-` `reject` 시 후보 비노출 및 `missing_*` 유지(`coverage: none`)
     - `MIS-` (`missing_*` / `unsupported_*`) `reject` 시 삭제하지 않고 `"예외로 확인됨"`(`waived`)에 `reason`과 함께 남기고 미해결 수에서 제외, 관련 원본 해시/본문 변경 시 `recheck`로 미해결 복귀
- **제외**:
  - 2차 AI 질문/후보(`origin: ai`)
  - 추론·유사도 기반 규칙(`R4`, `R5`, `R6`)
  - 원본 파일(`samples/a/src/`, `samples/a/expected/read/`, `samples/a/expected/items/`, `samples/a/kl.yaml`) 및 Go 코드 수정

## 2. 전수 대조 결과

### 입력 현황
- 항목(`samples/a/expected/items/`): 총 **19건**
  - `requirement`: 16건 (`PUMP` 7건, `VALVE` 2건, `COMMON` 7건)
  - `design`: 1건 (`DES-PUMP-001`)
  - `test`: 2건 (`TST-PUMP-001`, `TST-PUMP-002`)
- 원문 읽기 결과(`samples/a/expected/read/{code,docs,wiki}/*.json`): 총 **28개 파일, 비비밀 블록 130개**
  - `docs`: 12개 파일, `wiki`: 10개 파일, `code`: 6개 파일
  - `PUMP` 기능 매칭(`pump*`): `pump_controller.cpp`(함수 6), `pump_controller.h`(매크로 1, 상수 1, 타입 1), `pump_controller_test.cpp`(`*_test.*` → `test_code`, 함수 2)
  - `code_features` 미매칭: `complex_macros.h`(매크로 3, `partial`), `cp949_sensor.cpp`(상수 1, 함수 1; `L1-L1` `code_comment` 1건은 심볼 제외)
  - 읽기 실패(`failed`): `corrupt.cpp`(심볼 0)

### `[원문 기준]` ID 전수 스캔 결과
- **`kinds` ID (`REQ|DES|TST-...`)**: 총 **3건** (모두 `code` 블록, `docs`/`wiki` 0건)
  - `pump_controller.cpp` `L8-L15` (`checkPressure(double bar)`): `// REQ-PUMP-007` → `mentions` + `links`(`implements`, `hypothesis`)
  - `pump_controller.cpp` `L28-L31` (`flushLog()`): `// REQ-PUMP-999` → `mentions` + `mismatches`(`broken_reference`, `fact`)
  - `pump_controller_test.cpp` `L8-L13` (`testOverpressureStopsPump()`): `// REQ-PUMP-007` → `mentions` + `links`(`verifies`, `hypothesis`)
- **`ref_patterns` 조직 ID (`SRS-[0-9]{3,}`)**: **0건** (`org_refs: []`)
- **표 행 단위 언급 (`table_rows`)**: **0건** (`table_rows: []`)
- **추출 항목 본문(`body`) 전용 ID 경고 (`body_only_reference`)**: **0건** (`samples/a/expected/items/*.md` 19개 파일의 `body` 전수 검사 결과 ID 언급 없음)
- **떨어진 주석(`cp949_sensor.cpp` `L1-L1` `code_comment` 등) / 함수 본문 안 주석 / 문자열 리터럴**: ID 언급 **0건** (규칙상 존재 시 언급으로만 기록)

### 규칙 결과 건수 요약
| 구분 | 종류 | 건수 | 비고 |
|---|---|---:|---|
| 언급 (`mentions.yaml`) | `kind_id` 언급 | 3 | `REQ-PUMP-007` 2건, `REQ-PUMP-999` 1건 (`org_id` 0건, 경고 0건) |
| 연결 (`links.yaml`) | `fact` 연결 | 0 | `Implements:`/`Verifies:`/`Satisfies:` 줄 맨 앞 표시 없음 |
| 연결 (`links.yaml`) | `implements` (`rule:R1`, `hypothesis`) | 1 | `PumpController::checkPressure(double bar)` → `REQ-PUMP-007` |
| 연결 (`links.yaml`) | `verifies` (`rule:R1`, `hypothesis`) | 1 | `testOverpressureStopsPump()` → `REQ-PUMP-007` |
| 불일치 (`mismatches.yaml`) | `broken_reference` (`rule:R3`, `fact`) | 1 | `PumpController::flushLog()`의 `// REQ-PUMP-999` |
| 불일치 (`mismatches.yaml`) | `unsupported_code` (`rule:R7`, `hypothesis`) | 9 (+5) | `PUMP` 매칭 9건 중 1건(`checkPressure(double bar)`) `coverage: candidate`, 8건 `none` (`code_features` 미매칭 5건 별도) |
| 불일치 (`mismatches.yaml`) | `missing_implementation` (`rule:R7`, `hypothesis`) | 9 | `PUMP` 7건 + `VALVE` 2건 (`REQ-PUMP-007` `coverage: candidate`, 나머지 8건 `none`) |
| 불일치 (`mismatches.yaml`) | `missing_design` (`rule:R7`, `hypothesis`) | 9 | `PUMP` 7건 + `VALVE` 2건 (모두 `coverage: none`) |
| 불일치 (`mismatches.yaml`) | `missing_verification` (`rule:R7`, `hypothesis`) | 16 | 전체 16건 (`REQ-PUMP-007` `coverage: candidate`, 나머지 15건 `none`) |
| 불일치 (`mismatches.yaml`) | `unsupported_design` (`rule:R7`, `hypothesis`) | 1 | `DES-PUMP-001` (`coverage: none`) |
| 불일치 (`mismatches.yaml`) | `unsupported_test` (`rule:R7`, `hypothesis`) | 2 | `TST-PUMP-001`, `TST-PUMP-002` (`coverage: none`) |
| 보고 (`mismatches.yaml`) | `unmatched_code_features` | 2 파일 | `complex_macros.h`, `cp949_sensor.cpp` (`corrupt.cpp`는 읽기 실패) |
| 사람 확인 (`decisions.yaml`) | 시나리오 | 5 | `LNK-` `accept`/`reject`, `MIS-` `reject`(`waived`), `waived`/`accepted` 해시 불일치 `recheck` |

## 3. `samples/a/kl.yaml` 권장 추가 설정 (Go 구현 병합 시 반영)

현재 `samples/a/kl.yaml`에는 코드 원본과 `trace` 설정이 없다. 규칙 기반 `trace`를 활성화할 때 아래 설정을 추가하는 것을 권장한다.

```yaml
sources:
  - {name: docs, type: folder, path: docs}
  - {name: wiki, type: folder, path: wiki, format: confluence}
  - {name: code, type: folder, path: src, format: code}

links:
  satisfies:
    from: [design]
    to: [requirement]
  verifies:
    from: [test, test_code]
    to: [requirement]
  implements:
    from: [code]
    to: [design, requirement]
  refines:
    from: [requirement]
    to: [requirement]

trace:
  ref_patterns: ["SRS-[0-9]{3,}"]
  link_markers:
    implements: "Implements:"
    verifies:   "Verifies:"
    satisfies:  "Satisfies:"
  code_features:
    PUMP: ["pump*"]
    VALVE: ["valve*"]
  test_paths: ["*_test.*"]
  max_questions: 50
  require:
    missing_verification:   {kind: requirement, link: verifies}
    missing_design:         {kind: requirement, link: satisfies, features: [PUMP, VALVE]}
    missing_implementation: {kind: requirement, link: implements, features: [PUMP, VALVE]}
    unsupported_design:     {kind: design, link: satisfies}
    unsupported_test:       {kind: test, link: verifies}
    unsupported_code:       {kind: code, link: implements}
```
