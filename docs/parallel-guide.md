# 병렬 AI 개발 가이드 (5~6명 팀 운영 표준)

> 5~6명이 각자 Claude Code · OpenCode · Codex · Cursor 등 AI 코딩 에이전트를 사용해 동시에 개발할 때 **충돌 없이 속도를 내고 품질을 지키는 규칙**입니다.

---

## 1. 황금 원칙 4가지

1. **계약 먼저, 구현은 독립적으로**: Day-1에 확정된 `domain/models.py`, `wiki/models.py`, 7개 `*/base.py` 포트를 기준으로 각 트랙이 독립 개발합니다.
2. **소유 경로 격리**: 각 트랙은 자기 소유 폴더 + `tests/test_<track>_*.py` + `docs/tracks/<track>.md`만 수정합니다.
3. **공유 파일은 T1 단일 창구**: 공유 파일 수정이 필요하면 직접 건드리지 말고 자기 트랙 노트의 `## 통합 요청`에 적고, 주간 통합(또는 소규모 계약 PR) 시 T1과 함께 반영합니다.
4. **작성 에이전트 ≠ 리뷰 에이전트**: 모든 PR은 작성자가 쓴 모델/세션과 **다른 모델 또는 다른 팀원의 읽기 전용 세션**에서 적대적 리뷰(`scripts/review_prompt.sh <track>`)를 통과해야 합니다.

---

## 2. 트랙 구성 & 소유 경계

| 트랙 | 역할 | 소유 경로 | 테스트 접두사 |
|---|---|---|---|
| **T1** | 코어 · 보안 · 통합 리드 | `domain/`, `wiki/models.py`, `*/base.py`, `config.py`, `registry.py`, `cli.py`, `app.py`, `state.py`, `AGENTS.md`, `pyproject.toml` | `tests/test_t1_*.py` |
| **T2** | 수집 · Office 첨부 · PII | `sources/*` (`base/fixtures` 제외), `parsers/*` (`base` 제외), `pipeline/{normalize,attachments,pii}.py`, `commands/ingest*.py` | `tests/test_t2_*.py` |
| **T3** | LLM · Git 위키 · Lifecycle | `llm/*` (`base` 제외), `wiki/*` (`models` 제외), `sinks/*` (`base` 제외), `pipeline/{enrich,chunk,link}.py`, `commands/wiki*.py` | `tests/test_t3_*.py` |
| **T4** | 하이브리드 검색 · MCP · SoT | `store/*` (`base` 제외), `embed/*` (`base` 제외), `tools/*`, `serve/mcp_server.py`, `commands/{search,mcp}.py` | `tests/test_t4_*.py` |
| **T5** | 웹 콘솔 · HITL 승인 · 운영 | `web/*`, `ops/*`, `commands/{web,ops}.py` | `tests/test_t5_*.py` |
| **T6** | Agent Skills · Router · 평가 | `.agents/skills/*`, `skills/*`, `serve/{evaluate,ablation}.py`, `evaluations/`, `commands/{skill,eval}.py` | `tests/test_t6_*.py` |

> **5명 팀으로 운영할 경우**: T1과 T6을 1명이 겸임하거나, 초반 2주는 T5 인원이 T1/T4를 지원하고 3주차부터 Web UI에 집중하는 방식을 권장합니다.

---

## 3. 공유 파일 없이 기능 확장하는 법

| 하고 싶은 일 | 금지 ❌ | 권장 ✅ |
|---|---|---|
| 새 어댑터(커넥터/파서/스테이지/LLM/저장소/싱크) 추가 | `registry.py` 리스트 수정 | 해당 폴더에 새 `.py` 파일 추가 + `@registry.register("<name>")` |
| 새 CLI 명령 추가 | `cli.py` 직접 수정 | `commands/<cmd>.py`에 `register(sub)` + `run(args)` 작성 (자동 발견) |
| 트랙 전용 설정 추가 | `config.py` 수정 | TOML의 `[ext.<feature>]` 섹션 사용 (`settings.ext("<feature>")`) |
| 문서별 메타데이터 저장 | `domain/models.py` 수정 | `item.extras["<feature>"]` 딕셔너리 사용 |
| 무거운 의존성 import | 모듈 최상단 `import fastapi` 등 | 함수/메서드 내부에서 **lazy import** |

---

## 4. 일일 개발 워크플로 (Worktree + AI Agent)

### Step 1. 작업 환경 준비
```bash
# 본인 트랙 브랜치/워크트리 생성 (최초 1회)
scripts/tracks.sh up

# 또는 본인 트랙만 수동 브랜치 생성
git checkout -b feat/t2-office-parsers
```

### Step 2. AI 에이전트 세션 시작 (브리프 프롬프트 주입)
```bash
# 본인 트랙의 표준 시작 프롬프트 출력
scripts/tracks.sh prompt t2
```
출력된 프롬프트를 Claude Code / OpenCode / Codex / Cursor 새 세션의 첫 메시지로 붙여넣습니다.
에이전트는 반드시 **① 짧은 설계 메모 확인 → ② 테스트 작성 → ③ 구현 → ④ `pytest` & `ruff` 통과** 순서로 작업합니다.

### Step 3. 작업 중 공유 파일 변경이 필요해지면
에이전트가 공유 파일을 건드리지 않도록 막고, `docs/tracks/t2-acquisition.md`의 `## 통합 요청`에 아래 형식으로 기록합니다.
```markdown
- [ ] `pyproject.toml`: optional extra `office`에 `python-pptx>=1.0`, `python-docx>=1.1`, `openpyxl>=3.1` 추가 필요
- [ ] `app.py`: sync 파이프라인 기본 단계에 `parse-attachments` 연결 확인
```

### Step 4. PR 전 교차 적대적 리뷰
```bash
scripts/review_prompt.sh t2
```
출력된 프롬프트와 diff 요약을 **다른 모델 또는 다른 세션(읽기 전용)**에 전달합니다.
- `BLOCKER` / `MAJOR` 이슈는 반드시 수정 후 재검증합니다.
- `MINOR` / `NIT`는 선택 반영하거나 트랙 노트에 후속 과제로 남깁니다.

---

## 5. 주간 통합(Merge) 순서 & 6주 리듬

### 권장 머지 순서 (의존성 순)
```
T1 (계약/코어) ──▶ T4 (저장소/원본 툴) ──▶ T2 (수집/파싱/PII) ──▶ T3 (LLM/위키) ──▶ T5 (웹/운영) ──▶ T6 (Skills/평가)
```
매주 목~금 통합 타임에 위 순서대로 `main`에 머지하고, 머지 직후 각 트랙은 `git rebase main` 또는 `git merge main`으로 동기화합니다.

### 6주 마일스톤
- **Week 1 (Kickoff & Walking Skeleton)**: 요구사항·ADR 확정, T1 코어 앱 연결(`ka sync`/`ka search`), 각 트랙 최소 Mock 어댑터 + 테스트 뼈대 머지.
- **Week 2 (Core Vertical Slice)**: T2(Confluence/Office/PII), T3(Heuristic/LLM Enricher + `candidates/` Git 위키), T4(SQLite FTS5+Vector + 읽기 전용 P4/코드 검색) 1차 완성.
- **Week 3 (End-to-End Integration)**: 실제 사내 샘플 문서 10~20건으로 E2E 파이프라인 구동, T4 MCP 서버 연결, T5 Web 브라우저·HITL 리뷰 UI 1차 오픈.
- **Week 4 (Trust, Staleness & Skills)**: T3+T4 Perforce CL 기반 `stale` 자동 감지, T5 승인/반려·비용 대시보드, T6 4대 Agent Skills & Pre-Router 구현.
- **Week 5 (Evaluation & Hardening)**: T6 Golden Set 20~30건 정량 평가 & Ablation, 보안/예외 케이스 집중 보강(ZIP bomb, P4 차단, CSRF/인증, 64K 컨텍스트 예산).
- **Week 6 (Pilot & Release)**: 파일럿 팀 실사용 피드백 반영, 운영 런북·데모 정리, v1.0 릴리즈.
