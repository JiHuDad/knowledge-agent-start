# T4. 하이브리드 검색 · MCP 서버 · 원본(P4/코드) 조회 툴

## 1. 미션
**SQLite FTS5(BM25) + Vector RRF 하이브리드 검색**을 구현하고, 로컬 코드·읽기 전용 Perforce·로그를 안전하게 조회하는 **원본(Source of Truth) 툴**과 에이전트 연동용 **MCP 서버**를 구축합니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `src/knowledge_agent/store/*` (`base.py` 제외)
  - `src/knowledge_agent/embed/*` (`base.py` 제외)
  - `src/knowledge_agent/tools/*`
  - `src/knowledge_agent/serve/mcp_server.py`
  - `src/knowledge_agent/commands/{search,mcp}.py`
  - `tests/test_t4_*.py`
  - `docs/tracks/t4-retrieval-sot.md`
- **수정 금지**: `AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `*/base.py` 등 T1 공유 파일 (필요 시 `## 통합 요청`에 기록)

## 3. 핵심 산출물 (우선순위 순)
1. **SQLite FTS5 + Hybrid Store (`store/`, `embed/`)**:
   - `store/sqlite.py` (`@stores.register("sqlite")`): `KnowledgeItem` + `Chunk` 저장, FTS5 전문 검색, 계층(`wiki`/`source`/`attachment`) 필터링
   - `embed/hashing.py` (`@embedders.register("hashing")`): 오프라인/테스트용 결정론적 벡터 임베더 (`check_vectors` 통과)
   - `embed/openai_compat.py` (`@embedders.register("openai-compat")`): 클라우드/사내 임베딩 모델 어댑터
   - `store/hybrid.py` (`@stores.register("sqlite-hybrid")`): FTS5 + 코사인 유사도 벡터 검색을 RRF(Reciprocal Rank Fusion)로 결합, 임베더 공간(`name`/`dim`) 불일치 방지
2. **읽기 전용 Source of Truth 툴 (`tools/`)**:
   - `code_search.py`: 워크스페이스 루트 탈출(`../`) 방지 + ripgrep/Python 기반 파일·심볼 검색 (`file:line` 반환)
   - `p4_readonly.py`: **보안 핵심** — `shell=False` 배열 인자 실행, 읽기 명령 화이트리스트(`changes`, `describe`, `filelog`, `print`, `files`, `fstat`), 쓰기 명령(`submit`, `edit`, `delete`, `revert` 등) 및 위험 플래그(`-o`, `rsh:`, `-P`) 절대 차단
   - `log_inspect.py`: 로그 파일 범위 조회 및 민감정보 마스킹
3. **MCP 서버 (`serve/mcp_server.py`, `commands/mcp.py`)**:
   - 읽기 전용 MCP 툴 노출: `kb_search`, `kb_get_item`, `kb_list_index`, `code_search`, `p4_changes`, `p4_describe`, `p4_filelog`, `p4_print`
   - 로컬 `stdio` 전송 + 원격 HTTP 바인딩 시 Bearer 토큰 인증 강제

## 4. 완료 기준 (DoD)
- [ ] `sqlite` 및 `sqlite-hybrid` 저장소의 upsert/delete/search/RRF 단위 테스트 통과
- [ ] 다른 임베더 공간 혼합 시 명시적 오류로 차단됨 (`EmbeddingError`)
- [ ] `p4_readonly` 보안 테스트: 모든 쓰기 명령, 위험 플래그(`-o`, `rsh:`), 쉘 인젝션 패턴이 차단됨
- [ ] `code_search`가 워크스페이스 외부 경로 탐색(`../etc/passwd`)을 차단함
- [ ] MCP 툴 호출 계약 테스트 통과 (100% 오프라인, `mcp` 라이브러리 lazy import)
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T4: 하이브리드 검색 · MCP 서버 · 원본(P4/코드) 조회 툴] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 규칙과 포트 계약을 숙지해라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/t4-retrieval-sot.md
4. src/knowledge_agent/store/base.py, src/knowledge_agent/embed/base.py

작업 규칙:
- 반드시 T4 소유 경로와 `tests/test_t4_*.py`만 수정한다.
- 공유 파일(`pyproject.toml`, `config.py`, `registry.py`, `*/base.py`)은 절대 수정하지 말고 `docs/tracks/t4-retrieval-sot.md`의 `## 통합 요청`에 기록한다.
- 보안 불변식: `p4_readonly`는 `shell=False` + 읽기 명령 화이트리스트 + 위험 플래그(`-o`, `rsh:`) 차단을 강제하고, `code_search`는 워크스페이스 경로 이탈을 차단한다.
- 무거운 의존성(`mcp`, `numpy`, `httpx` 등)은 함수 내부에서 lazy import한다.
- 모든 테스트는 외부 서버/실제 p4 바이너리 없이 mock과 임시 디렉터리로 100% 오프라인 통과해야 한다.

첫 번째 작업:
1) `src/knowledge_agent/store/sqlite.py` (`@stores.register("sqlite")`)
2) `src/knowledge_agent/embed/hashing.py` (`@embedders.register("hashing")`)
3) `src/knowledge_agent/store/hybrid.py` (`@stores.register("sqlite-hybrid")`)
4) `tests/test_t4_store.py`
를 설계·구현하고 `uv run pytest -q` 및 `uv run ruff check src tests`로 검증해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- T1에게 요청할 공유 파일 변경사항을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
