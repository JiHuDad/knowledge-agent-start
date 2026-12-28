# AGENTS.md — Parallel AI Development Rules (All Agents & Tracks)

> **Always-On Policy**: 이 규칙은 이 저장소에서 작업하는 **모든 AI 코딩 에이전트**(Claude Code, OpenCode, Codex, Cursor, Antigravity 등)와 개발자에게 상시 적용됩니다.

---

## 1. 파일 소유권 & 공유 파일 보호 (충돌 방지)

1. **자기 트랙 소유 경로만 수정한다**: 각 트랙의 소유 디렉터리와 자기 테스트 파일(`tests/test_<track>_*.py`), 자기 트랙 노트(`docs/tracks/<track>.md`)만 수정한다.
2. **공유 파일 직접 수정 금지**: 아래 파일은 **T1(코어·통합 리드)**만 수정한다.
   - `AGENTS.md`, `CLAUDE.md`, `pyproject.toml`, `uv.lock`, `Makefile`, `README.md`
   - `config/knowledge-agent.example.toml`
   - `src/knowledge_agent/domain/models.py`, `src/knowledge_agent/wiki/models.py`
   - `src/knowledge_agent/config.py`, `src/knowledge_agent/registry.py`, `src/knowledge_agent/cli.py`, `src/knowledge_agent/app.py`, `src/knowledge_agent/state.py`
   - `src/knowledge_agent/*/base.py` (7개 포트 인터페이스)
3. **공유 파일 변경이 필요할 때**: 직접 수정하지 말고 자기 트랙 노트(`docs/tracks/<track>.md`)의 **`## 통합 요청`** 섹션에 필요한 변경(새 필드, 새 의존성, 설정 키, 문서)을 구체적으로 기록하고, 통합 시 T1과 함께 반영한다.

---

## 2. 확장 지점(Extension Points) 사용 규칙

공유 파일을 건드리지 않고 기능을 추가하기 위해 아래 확장 지점만 사용한다.

- **어댑터 추가**: `sources/`, `parsers/`, `pipeline/`, `llm/`, `embed/`, `store/`, `sinks/` 아래에 모듈을 추가하고 `@registry.register("<name>")` 데코레이터로 등록한다.
- **무거운 외부 라이브러리**: `anthropic`, `openai`, `fastapi`, `python-pptx`, `python-docx`, `openpyxl`, `numpy`, `mcp` 등은 모듈 최상단이 아니라 **함수/어댑터 실행 시점에 lazy import**한다.
- **CLI 서브커맨드 추가**: `src/knowledge_agent/commands/<cmd>.py`에 `register(sub)`와 `run(args)`를 구현하면 `cli.py` 수정 없이 자동 등록된다.
- **기능별 설정**: `config.py`를 수정하지 말고 TOML의 `[ext.<feature>]` 테이블을 사용한다.
- **문서별 부가 데이터**: `KnowledgeItem.extras["<feature>"]` 네임스페이스 딕셔너리를 사용한다.

---

## 3. 신뢰 · 보안 · 품질 불변식 (절대 우회 금지)

1. **PII · 시크릿 마스킹 필수**: LLM 호출 전 파이프라인은 반드시 PII 마스킹 단계(`mask` 또는 `redact`)를 통과해야 한다.
2. **Knowledge 오염 방지 (Candidate Quarantine)**: AI 컴파일러·에이전트가 생성한 위키 초안은 항상 `candidates/`에 `verification_status: unverified_candidate`로만 저장한다. 정본(`verified`) 직접 덮어쓰기를 금지하며, 승격은 1차 원본 근거 확인 + 스키마 검증 + 인간 리뷰어 승인 후에만 허용한다.
3. **읽기 전용 원본 조회 (Read-First)**: Perforce(`p4`), 코드 검색, 로그 조회, MCP 서버는 읽기 전용만 허용한다. `p4`는 `shell=False` 배열 인자 + 읽기 명령 화이트리스트 + 위험 플래그(`-o`, `rsh:`) 차단을 강제한다.
4. **Office 첨부 격리**: PPTX/DOCX/XLSX 파싱은 매크로를 실행하지 않으며, 별도 프로세스 격리 + 크기/압축비/CPU/메모리 상한을 준수한다.
5. **Web & 원격 MCP 인증**: Web 콘솔의 모든 변경 요청은 인증 + Origin/CSRF 검증을 필수로 하며, 외부 바인딩 시 HTTPS(Web) / Bearer 토큰(MCP)을 강제한다.
6. **실패 격리 & 무음 절단 금지**: 단일 문서·첨부 실패가 전체 동기화를 멈추지 않도록 격리한다. 긴 본문을 임의로 잘라내지 말고 스킵(`EnrichmentSkipped` / `StageSkipped`)으로 보고한다.
7. **사실과 추론의 분리**: 모든 기술 분석·Q&A 출력은 확인된 사실(`[Fact]`, 출처 필수)과 추론(`[Hypothesis]` / `[Unknown]`)을 구분한다. 존재하지 않는 파일·CL·기능을 지어내지 않는다.

---

## 4. 테스트 · 브랜치 · 리뷰 규칙

1. **100% 오프라인 테스트**: 모든 단위/통합 테스트는 실제 외부 LLM API나 사내 서버 없이 `fixtures` / mock으로 통과해야 한다.
2. **PR 게이트**: 커밋·PR 전 반드시 `uv run pytest -q`와 `uv run ruff check src tests`가 100% 통과해야 한다.
3. **테스트·정책 완화 금지**: 테스트를 통과시키기 위해 다른 트랙의 테스트나 보안 검증을 임의로 삭제·완화하지 않는다.
4. **브랜치 격리**: `main`에 직접 커밋·푸시하지 않고 `feat/<track>-<topic>` 브랜치에서 작업한다.
5. **교차 적대적 리뷰**: PR 머지 전 작성자와 다른 모델(또는 다른 팀원 세션)로 읽기 전용 적대적 리뷰(`scripts/review_prompt.sh <track>`)를 수행해 `BLOCKER`/`MAJOR` 0건을 확인한다.
