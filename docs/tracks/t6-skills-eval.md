# T6. Agent Skills · Pre-Router · 정량 평가

## 1. 미션
재사용 가능한 엔지니어링 분석 절차를 **L1/L2/L3 Progressive Disclosure Skills**로 표준화하고, 요청을 정확히 분기하는 **결정론적 Pre-Router**와 **Golden Set 기반 정량 평가·Ablation 체계**를 구축합니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `.agents/skills/*`
  - `src/knowledge_agent/skills/*`
  - `src/knowledge_agent/serve/evaluate.py`
  - `src/knowledge_agent/serve/ablation.py`
  - `src/knowledge_agent/commands/{skill,eval}.py`
  - `evaluations/*`
  - `tests/test_t6_*.py`
  - `docs/tracks/t6-skills-eval.md`
- **수정 금지**: `AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `wiki/models.py`, `*/base.py` 등 T1 공유 파일 (필요 시 `## 통합 요청`에 기록)

## 3. 핵심 산출물 (우선순위 순)
1. **3단계 Progressive Disclosure Skill 로더 (`skills/loader.py`)**:
   - **L1 Discovery**: `.agents/skills/*/SKILL.md` frontmatter(`name`, `description`)만 스캔 (스킬당 <= 150 토큰 예산 검증)
   - **L2 Activation**: 선택된 스킬의 `SKILL.md` 본문만 로드 (<= 500줄 검증)
   - **L3 Resource Loading**: `references/`, `assets/`는 필요 시점에만 Top-K 예산 내에서 로드
2. **결정론적 Pre-Router (`skills/router.py`)**:
   - 명시적 지정(`--skill <name>`) 최우선, 그 외 키워드/의도 규칙으로 4대 스킬 매칭
   - 신뢰도가 낮으면 무리하게 스킬을 고르지 않고 기본 거버넌스 워크플로(`AGENTS.md`)로 안전 폴백
3. **4대 핵심 Agent Skills (`.agents/skills/`)**:
   - `feature-analysis/SKILL.md`: 요구사항·설계서·위키·코드·P4 CL 통합 분석 및 스펙–구현 대조
   - `source-code-analysis/SKILL.md`: 함수/클래스/심볼 호출 관계·데이터 흐름·P4 이력 분석
   - `knowledge-ingestion/SKILL.md`: 문서·Office 첨부 수집 → PII 마스킹 → `candidates/` 생성 절차
   - `knowledge-validation/SKILL.md`: 위키 최신성(`stale`), 출처 정합성, 설계–코드 충돌 검증 절차
4. **정량 평가 & Ablation 하네스 (`serve/evaluate.py`, `serve/ablation.py`, `evaluations/`)**:
   - Golden Set JSONL 포맷 정의 및 초기 샘플 20건+ 구축 (정상 질의 + 존재하지 않는 기능/문서 abstention 케이스 포함)
   - 지표 계산: Recall@K, MRR, 출처 인용률, 비존재 항목 환각률(0% 목표), 컨텍스트 토큰 예산 준수율
   - Ablation 비교: FTS5 단독 vs Hybrid(FTS5+Vector), Skill 미사용 vs Pre-Router+Skill 비교 리포트

## 4. 완료 기준 (DoD)
- [ ] Skill 로더가 L1(<=150토큰)/L2(<=500줄) 예산 위반을 검증하고, 4대 핵심 스킬을 정상 로드함
- [ ] Pre-Router 정확도 테스트(명시 지정, 4대 스킬 라우팅, 모호한 질의 안전 폴백) 통과
- [ ] 평가 하네스가 Golden Set에 대해 Recall@5, MRR, Abstention 리포트를 오프라인으로 산출함
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T6: Agent Skills · Pre-Router · 정량 평가] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 규칙과 아키텍처를 숙지해라:
1. AGENTS.md
2. docs/prd.md, docs/design-hld.md
3. docs/tracks/t6-skills-eval.md

작업 규칙:
- 반드시 T6 소유 경로(`.agents/skills/*`, `src/knowledge_agent/skills/*`, `src/knowledge_agent/serve/{evaluate,ablation}.py`, `evaluations/*`, `tests/test_t6_*.py`)만 수정한다.
- 공유 파일(`AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `*/base.py`)은 직접 수정하지 말고 `docs/tracks/t6-skills-eval.md`의 `## 통합 요청`에 기록한다.
- Skill 파일에는 변동이 잦은 프로젝트 사실(특정 CL 번호, 하드코딩된 문서 URL 등)을 넣지 말고 재사용 가능한 절차와 검증 체크리스트만 작성한다.
- 모든 테스트는 외부 LLM 없이 결정론적 mock/fixture로 100% 오프라인 통과해야 한다.

첫 번째 작업:
1) `src/knowledge_agent/skills/loader.py` (L1/L2/L3 Progressive Disclosure 로더 + 예산 검증)
2) `src/knowledge_agent/skills/router.py` (결정론적 Pre-Router + 안전 폴백)
3) `.agents/skills/{feature-analysis,source-code-analysis,knowledge-ingestion,knowledge-validation}/SKILL.md` 초안
4) `tests/test_t6_skills.py`
를 설계·구현하고 `uv run pytest -q` 및 `uv run ruff check src tests`로 검증해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- T1에게 요청할 공유 파일 변경사항을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
