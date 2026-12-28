# T1. 코어 아키텍처 · 보안 불변식 · 통합 리드

## 1. 미션
팀 전체가 충돌 없이 병렬 개발할 수 있도록 **도메인 모델, 7개 포트 계약, 레지스트리, 설정/상태 관리, 핵심 오케스트레이션(`app.py`, `state.py`) 및 주간 통합**을 책임집니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `AGENTS.md`, `CLAUDE.md`, `pyproject.toml`, `uv.lock`, `Makefile`, `README.md`
  - `config/knowledge-agent.example.toml`
  - `src/knowledge_agent/domain/*`, `src/knowledge_agent/wiki/models.py`
  - `src/knowledge_agent/{sources,parsers,pipeline,llm,embed,store,sinks}/base.py`
  - `src/knowledge_agent/{config,registry,cli,app,state}.py`
  - `src/knowledge_agent/sources/fixtures.py`
  - `tests/test_t1_*.py`, `tests/test_starter_contracts.py`
  - `docs/tracks/t1-core.md`, `docs/{prd,design-hld,parallel-guide}.md`
- **다른 트랙 영역 직접 수정 금지**: 어댑터/UI/Skills 구현은 T2~T6에 맡기고, 통합 시 충돌 조정만 수행합니다.

## 3. 핵심 산출물 (우선순위 순)
1. **State & Sync Orchestrator (`state.py`, `app.py`)**:
   - `StateStore`: 마지막 동기화 시각(`since`), 문서별 `version`/`content_hash` 체크포인트 저장
   - `App.sync()`: Source → Missing-doc completeness check(`ReportsExpected`) → Pipeline → Store → Sinks 실행 및 단일 문서 실패 격리
   - `App.search()`: Store 검색 진입점
2. **CLI 코어 명령 (`commands/sync.py`, `commands/status.py`)**:
   - `ka sync`, `ka status`, `ka plugins` 동작
3. **주간 통합 관리**:
   - 각 트랙 노트의 `## 통합 요청`을 수집해 계약 변경·의존성(`pyproject.toml`) 반영
   - 주간 머지 순서(`T1 → T4 → T2 → T3 → T5 → T6`) 리드 및 통합 테스트 통과 유지

## 4. 완료 기준 (DoD)
- [ ] `fixtures` 커넥터 + mock Stage/Store/Sink 조합으로 `App.sync()` End-to-End 오프라인 테스트 통과
- [ ] `ReportsExpected` 기반 누락 문서 재요청(retry) 및 실패 격리 테스트 통과
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T1: 코어 아키텍처·통합 리드] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 프로젝트 규칙과 아키텍처를 숙지해라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/t1-core.md

작업 규칙:
- T1 소유 경로(domain/, wiki/models.py, */base.py, config.py, registry.py, cli.py, app.py, state.py, tests/test_t1_*.py)만 수정한다.
- 도메인 모델은 Zero-I/O 원칙을 유지하고, 7개 포트 인터페이스는 하위 호환성을 깨지 않도록 신중히 설계한다.
- 모든 테스트는 외부 네트워크/LLM 없이 100% 오프라인으로 통과해야 한다.
- 구현 전 5~10줄의 간단한 설계 계획을 먼저 제시하고, 테스트와 구현을 함께 작성한 뒤 `uv run pytest -q`와 `uv run ruff check src tests`로 검증해라.

첫 번째 작업:
`src/knowledge_agent/state.py`와 `src/knowledge_agent/app.py`를 설계·구현하고,
`fixtures` 커넥터의 `withhold` 기능을 활용한 누락 문서 재요청 및 단일 문서 실패 격리 테스트(`tests/test_t1_sync.py`)를 작성해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- 다른 트랙에서 받은 통합 요청 처리 현황을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
