# T2. 원천 수집 · Office 첨부 파싱 · PII 마스킹

## 1. 미션
Confluence 등 사내 원천 문서를 안전하고 누락 없이 수집하고, 첨부된 **PPTX/DOCX/XLSX**에서 정확한 위치(`locator`)와 텍스트를 격리 파싱하며, **LLM 호출 전 PII·시크릿을 결정론적으로 마스킹**합니다.

## 2. 소유 경로
- **소유 (수정 가능)**
  - `src/knowledge_agent/sources/*` (`base.py`, `fixtures.py` 제외)
  - `src/knowledge_agent/parsers/*` (`base.py` 제외)
  - `src/knowledge_agent/pipeline/normalize.py`
  - `src/knowledge_agent/pipeline/attachments.py`
  - `src/knowledge_agent/pipeline/pii.py`
  - `src/knowledge_agent/commands/ingest*.py` (필요 시)
  - `tests/test_t2_*.py`
  - `docs/tracks/t2-acquisition.md`
- **수정 금지**: `AGENTS.md`, `pyproject.toml`, `config.py`, `registry.py`, `domain/models.py`, `*/base.py` 등 T1 공유 파일 (필요 시 아래 `## 통합 요청`에 기록)

## 3. 핵심 산출물 (우선순위 순)
1. **NormalizeStage (`pipeline/normalize.py`)**:
   - Confluence storage/HTML 본문을 구조화된 Markdown(제목 계층, 표, 코드블록 보존)으로 변환
2. **PiiStage (`pipeline/pii.py`)**:
   - 이메일, 전화번호, 주민/사번 패턴, API 키/Bearer 토큰/비밀키를 탐지해 `mask` 또는 `redact` 처리
   - `item.body_markdown`과 첨부 파싱 결과를 모두 마스킹하고 통계를 `item.extras["pii"]`에 기록
   - **불변식**: LLM/Enricher 단계 이전에 항상 실행 가능해야 함
3. **Office 첨부 보안 검증 & 파서 (`parsers/`)**:
   - 공통 OOXML 보안 검사: 파일 크기 제한, ZIP bomb(압축 해제 크기/압축비/엔트리 수), 경로 이탈(`../`), 심볼릭 링크, 매크로/OLE2 차단
   - 서브프로세스 격리 워커(타임아웃/메모리 상한)
   - `pptx.py` (슬라이드 번호 + 발표자 노트 `slide N`), `docx.py` (헤딩/문단/표 `section`), `xlsx.py` (시트/셀 범위 `Sheet!A1:D20`, 행/열 상한)
   - `ParseAttachmentsStage (`pipeline/attachments.py`)`: 단일 첨부 실패 시 문서를 중단하지 않고 `ParsedAttachment(status="failed")`로 격리
4. **Confluence / 스크립트 커넥터 (`sources/`)**:
   - 사내 스크립트 연동용 `skill_script.py` (JSONL 스트리밍 + `ReportsExpected` 지원, 환경변수 화이트리스트)
   - (선택) Confluence REST API 커넥터 (`confluence.py`, 페이지네이션·첨부 스테이징·증분 `since`)

## 4. 완료 기준 (DoD)
- [ ] HTML/Storage → Markdown 정규화 단위 테스트 통과
- [ ] PII 마스킹 테스트: 이메일/전화/토큰이 `mask`/`redact` 모드 모두에서 원문 노출 0건
- [ ] Office 보안 테스트: ZIP bomb, `../` 경로 이탈, 크기 초과, 손상 파일이 예외로 안전 차단·격리됨
- [ ] PPTX/DOCX/XLSX 샘플 파싱 시 정확한 `locator`가 추출됨 (무거운 라이브러리는 lazy import)
- [ ] `uv run pytest -q` 및 `uv run ruff check src tests` 100% 통과 (100% 오프라인)

---

## 5. AI 에이전트 시작 프롬프트 (복사해서 사용)

```text
너는 Knowledge Agent 프로젝트의 [T2: 원천 수집 · Office 첨부 파싱 · PII 마스킹] 전담 시니어 엔지니어다.

먼저 아래 문서를 읽고 규칙과 포트 계약을 숙지해라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/t2-acquisition.md
4. src/knowledge_agent/sources/base.py, src/knowledge_agent/parsers/base.py, src/knowledge_agent/pipeline/base.py

작업 규칙:
- 반드시 T2 소유 경로와 `tests/test_t2_*.py`만 수정한다.
- `pyproject.toml`, `config.py`, `registry.py`, `*/base.py` 등 공유 파일은 절대 직접 수정하지 말고, 필요한 변경은 `docs/tracks/t2-acquisition.md`의 `## 통합 요청`에 기록한다.
- `python-pptx`, `python-docx`, `openpyxl` 등 외부 의존성은 함수 내부에서 lazy import한다.
- 모든 새 스테이지/파서/커넥터는 `@registry.register("<name>")`로 자동 등록되게 구현한다.
- 모든 테스트는 외부 네트워크 없이 로컬 fixture/임시 파일로 100% 오프라인 통과해야 한다.

첫 번째 작업:
1) `src/knowledge_agent/pipeline/normalize.py` (`@stages.register("normalize")`)
2) `src/knowledge_agent/pipeline/pii.py` (`@stages.register("pii")`)
3) `tests/test_t2_normalize_pii.py`
를 먼저 설계·구현하고 `uv run pytest -q` 및 `uv run ruff check src tests`로 검증해라.
```

---

## 설계 메모
<!-- 구현하며 내린 주요 설계 판단을 기록하세요 -->

## 통합 요청
<!-- T1에게 요청할 공유 파일 변경사항 (예: pyproject.toml optional deps)을 기록하세요 -->

## 리뷰 대응
<!-- 교차 적대적 리뷰 지적 사항과 해결 내역을 기록하세요 -->
