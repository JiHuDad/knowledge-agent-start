# T3. 하이브리드 LLM · Git 위키 컴파일 · Lifecycle

## 1. 미션
**하이브리드 LLM(클라우드 Claude/OpenAI + 사내 GPU vLLM + 오프라인 Heuristic)**으로 문서를 구조화하고, Git 기반 표준 위키를 생성·검증하되 **AI 초안은 `candidates/`에 격리하고 인간 승인 시에만 `verified`로 승격**되는 신뢰 가능한 지식 생명주기를 구현합니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `src/knowledge_agent/llm/*` (`base.py` 제외)
  - `src/knowledge_agent/wiki/*` (`models.py` 제외)
  - `src/knowledge_agent/sinks/*` (`base.py` 제외)
  - `src/knowledge_agent/pipeline/{enrich,chunk,link}.py`
  - `src/knowledge_agent/commands/wiki*.py`
  - `tests/test_t3_*.py`
  - `docs/tracks/t3-knowledge-wiki.md`
- **수정 금지**: `AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `wiki/models.py`, `*/base.py` 등 T1 공유 파일 (필요 시 `## 통합 요청`에 기록)

## 3. 핵심 산출물 (우선순위 순)
1. **Heuristic + Hybrid LLM Enricher (`llm/`)**:
   - `heuristic.py` (`@enrichers.register("heuristic")`): 오프라인/무비용 개발용 규칙 기반 요약·토픽·엔티티 추출
   - `openai_compat.py` (`@enrichers.register("openai-compat")`): 사내 GPU vLLM / OpenAI 호환 엔드포인트 어댑터 (64K 컨텍스트 입력 예산 60~65% 관리, 초과 시 무음 절단 금지 → `EnrichmentSkipped`)
   - `claude.py` (`@enrichers.register("claude")`): 클라우드 Claude API 어댑터 (lazy import)
2. **Enrich · Chunk · Link 스테이지 (`pipeline/`)**:
   - `enrich.py`: `EnrichmentSkipped`를 `StageSkipped`로 안전 격리
   - `chunk.py`: Markdown 헤딩 경로(`heading_path`)를 보존하는 문자/오버랩 청킹
   - `link.py`: 내부 위키 링크 및 공통 토픽 관계(`Relation`) 추출
3. **Git 위키 엔진 & Candidate Quarantine (`wiki/`, `sinks/git_wiki.py`)**:
   - Frontmatter 직렬화/파싱 (`WikiPage` ↔ Markdown YAML frontmatter)
   - `WikiValidator`: 결정론적 스키마 v2 검증, 경로 이탈 차단, **Self-Citation Loop 차단**(`sources[]`에 1차 원본 최소 1건 필수), `verified` 직접 덮어쓰기 차단
   - `GitWikiRepo` & `GitWikiSink`: AI 컴파일 결과는 항상 `candidates/`에 `unverified_candidate`로 저장, `promote_candidate()`로 인간 승인 시 정본 승격 + Git 커밋
   - `lint.py` & `stale.py`: 깨진 링크/고아 문서/충돌 감지 및 코드·Perforce CL 변경에 따른 `stale` 마킹

## 4. 완료 기준 (DoD)
- [ ] `heuristic` Enricher + `enrich`/`chunk`/`link` 스테이지 오프라인 테스트 통과
- [ ] `openai-compat` / `claude` 어댑터는 mock HTTP 클라이언트로 응답 파싱·예산 초과 `EnrichmentSkipped`·오류 격리 검증
- [ ] `WikiValidator`가 `verified` 직접 덮어쓰기, 1차 출처 없는 자기인용(Self-Citation), 경로 이탈을 차단함
- [ ] `candidates/` 저장 → `promote_candidate()` 승격 → Git 커밋 → `stale` 전환 전체 생명주기 테스트 통과
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T3: 하이브리드 LLM · Git 위키 컴파일 · Lifecycle] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 규칙과 계약을 숙지해라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/t3-knowledge-wiki.md
4. src/knowledge_agent/wiki/models.py, src/knowledge_agent/llm/base.py, src/knowledge_agent/sinks/base.py

작업 규칙:
- 반드시 T3 소유 경로와 `tests/test_t3_*.py`만 수정한다.
- `wiki/models.py`, `domain/models.py`, `config.py`, `registry.py`, `pyproject.toml` 등 공유 파일은 절대 수정하지 말고 `docs/tracks/t3-knowledge-wiki.md`의 `## 통합 요청`에 기록한다.
- 핵심 불변식: AI 컴파일러가 생성한 위키 초안은 무조건 `candidates/`에 `verification_status: unverified_candidate`로만 기록하며, `verified` 정본을 절대 직접 덮어쓰지 않는다.
- 긴 본문은 무음 절단하지 말고 `EnrichmentSkipped`를 발생시킨다.
- 모든 테스트는 실제 LLM API 호출 없이 mock/fixture로 100% 오프라인 통과해야 한다.

첫 번째 작업:
1) `src/knowledge_agent/llm/heuristic.py` (`@enrichers.register("heuristic")`)
2) `src/knowledge_agent/pipeline/chunk.py` (`@stages.register("chunk")`)
3) `src/knowledge_agent/pipeline/enrich.py` (`@stages.register("enrich")`)
4) `tests/test_t3_pipeline.py`
를 설계·구현하고 `uv run pytest -q` 및 `uv run ruff check src tests`로 검증해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- T1에게 요청할 공유 파일 변경사항을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
