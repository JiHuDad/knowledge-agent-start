# T5. 통합 웹 콘솔 · HITL 승인 · 운영 관제

## 1. 미션
팀원과 리뷰어가 브라우저에서 **위키 탐색, `candidates/` 후보 리뷰·승인(HITL), 출처 기반 Q&A 채팅, 동기화·비용·최신성 관제**를 한 곳에서 수행할 수 있는 통합 웹 콘솔과 운영 도구를 구현합니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `src/knowledge_agent/web/*`
  - `src/knowledge_agent/ops/*`
  - `src/knowledge_agent/commands/{web,ops}.py`
  - `tests/test_t5_*.py`
  - `docs/tracks/t5-web-ops.md`
- **수정 금지**: `AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `wiki/models.py`, `*/base.py` 등 T1 공유 파일 (필요 시 `## 통합 요청`에 기록)

## 3. 핵심 산출물 (우선순위 순)
1. **웹 API 백엔드 & 보안 미들웨어 (`web/`)**:
   - FastAPI 기반 서버 (`fastapi`/`uvicorn`은 lazy import)
   - **보안 불변식**: 모든 변경(POST/PUT/DELETE) 요청에 인증 + Origin/CSRF 검증 강제, 로컬 바인딩(`127.0.0.1`) 기본 및 외부 바인딩 시 HTTPS/토큰 검증
   - 핵심 API 엔드포인트:
     - `GET /api/health`, `GET /api/stats`: 시스템 상태, 위키 수량(verified/candidate/stale), 비용 요약
     - `GET /api/wiki`, `GET /api/wiki/{path}`: 위키 목록/본문/출처 조회
     - `GET /api/reviews`, `POST /api/reviews/approve`, `POST /api/reviews/reject`, `POST /api/reviews/revalidate`: HITL 후보 승인·반려·stale 재검증
     - `POST /api/chat`: 검색 + 출처 인용 기반 Q&A (`[Fact]`/`[Hypothesis]`/`[Unknown]` 분리)
2. **프론트엔드 UI (`web/static/`)**:
   - 깔끔한 라이트 모드 4탭 콘솔: **위키 브라우저 · HITL 리뷰(원본 대비/승인) · Q&A 채팅 · 운영 대시보드**
   - 외부 CDN 의존 없는 정적 HTML/CSS/JS (사내 어디서나 즉시 동작)
3. **운영 관제 (`ops/`)**:
   - `ledger.py`: LLM 토큰·비용 원장(JSONL/SQLite) 및 예산(`max_budget_usd`) 초과 경보
   - `health.py`: 동기화 상태, stale 문서 비율, 최근 실패 문서 집계

## 4. 완료 기준 (DoD)
- [ ] FastAPI `TestClient` 기반 모든 주요 API 오프라인 테스트 통과 (mock Store/WikiRepo 사용)
- [ ] 보안 테스트: 인증 누락·잘못된 Origin/CSRF 요청이 401/403으로 차단됨, 경로 이탈(`../`) 위키 조회 차단
- [ ] HITL 승인 API 호출 시 `candidates/` → `verified` 전환 경로가 정확히 호출되고 감사 로그가 남음
- [ ] 비용 원장 기록 및 예산 초과 감지 테스트 통과
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T5: 통합 웹 콘솔 · HITL 승인 · 운영 관제] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 규칙과 아키텍처를 숙지해라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/t5-web-ops.md
4. src/knowledge_agent/wiki/models.py, src/knowledge_agent/store/base.py

작업 규칙:
- 반드시 T5 소유 경로(`web/*`, `ops/*`, `commands/{web,ops}.py`, `tests/test_t5_*.py`)만 수정한다.
- `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `wiki/models.py` 등 공유 파일은 직접 수정하지 말고 `docs/tracks/t5-web-ops.md`의 `## 통합 요청`에 기록한다.
- 보안 불변식: 모든 변경 API(POST/PUT/DELETE)는 인증 + Origin/CSRF 검증을 강제하고, 위키 경로 파라미터는 경로 이탈(`../`)을 차단한다.
- `fastapi`, `uvicorn` 등 웹 의존성은 함수 내부에서 lazy import한다.
- 모든 테스트는 mock Store/WikiRepo와 임시 디렉터리로 100% 오프라인 통과해야 한다.

첫 번째 작업:
1) `src/knowledge_agent/ops/ledger.py` (LLM 비용·토큰 원장 및 예산 경고)
2) `src/knowledge_agent/web/security.py` (인증 + Origin/CSRF 검증 + 안전한 경로 정규화)
3) `tests/test_t5_ops_security.py`
를 설계·구현하고 `uv run pytest -q` 및 `uv run ruff check src tests`로 검증해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- T1에게 요청할 공유 파일 변경사항(예: pyproject.toml web extra에 fastapi/uvicorn 추가)을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
