# Knowledge Agent — 상위 설계서 (HLD)

> **목적**: 5~6명이 독립적으로 상세 설계(LLD)와 구현을 진행할 수 있도록 **시스템 경계, 5-Layer 아키텍처, 7개 핵심 포트(DIP), 데이터·상태 흐름, 보안·비용 가드레일**을 정의합니다.
> 전체 17개 표준 UML/C4 다이어그램은 [`kickoff/index.html`](../kickoff/index.html)에서 인터랙티브하게 확인할 수 있습니다.

---

## 1. 아키텍처 원칙

1. **Source of Truth 최우선 (3-Layer Knowledge)**
   - **L0 원천(SoT)**: 승인 설계서, 소스 코드, Perforce CL/Rev, 테스트·로그 (항상 최상위 권위)
   - **L1 정본 위키(`verified`)**: Git에 버전 관리되는 Markdown 위키 + 출처 메타데이터 (인간 승인 필수)
   - **L2 검색 인덱스(Query DB)**: SQLite FTS5 + Vector 인덱스 (언제든 L0/L1에서 재구축 가능)
2. **Hexagonal Architecture (Ports & Adapters)**
   - 도메인 모델(`domain/models.py`, `wiki/models.py`)은 외부 I/O와 서드파티 라이브러리를 전혀 알지 못한다(Zero-I/O).
   - 7개 `Protocol` 포트(`sources`, `parsers`, `pipeline`, `llm`, `embed`, `store`, `sinks`)가 트랙 간 계약 경계 역할을 한다.
   - 어댑터는 파일 추가 + `@registry.register("<name>")` 데코레이터만으로 자동 발견된다.
3. **Hybrid LLM (클라우드 + 사내 GPU)**
   - 사내 망분리 제약이 없으므로 클라우드 LLM(Claude/OpenAI)과 사내 GPU LLM(vLLM OpenAI-호환)을 동일한 `Enricher` / `WikiCompiler` 포트 뒤에서 설정으로 전환한다.
   - 비용 절감 및 오프라인 테스트를 위해 `heuristic` 모드를 항상 기본 제공한다.
4. **Defense-in-Depth (실용 보안 & 오염 방지)**
   - PII 마스킹(LLM 호출 전 강제), Candidate 격리(`candidates/` → HITL 승인 → `verified`), Perforce 읽기 전용 화이트리스트, Office 파싱 프로세스 격리, Web 인증/CSRF + 원격 MCP Bearer 인증을 코어 불변식으로 유지한다.

---

## 2. 5-Layer 시스템 구조

```
┌─────────────────────────────────────────────────────────────────────────┐
│ L5. Interface & Operations                                              │
│     ka CLI · Web Console (Browser/Review/Chat/Ops) · MCP Server         │
├─────────────────────────────────────────────────────────────────────────┤
│ L4. Governance & Agent Skills                                           │
│     AGENTS.md · L1/L2/L3 Progressive Skills · Pre-Router · Evaluator    │
├─────────────────────────────────────────────────────────────────────────┤
│ L3. Knowledge & Retrieval                                               │
│     Git Wiki (Schema v2, candidates/ vs verified) · SQLite FTS5+Vector  │
├─────────────────────────────────────────────────────────────────────────┤
│ L2. Acquisition & Processing Pipeline                                   │
│     Source Connectors · Office Parsers · Normalize · PII · Enrich · Chunk│
├─────────────────────────────────────────────────────────────────────────┤
│ L1. Core Domain & Ports (Zero-I/O, T1 소유)                              │
│     domain/models.py · wiki/models.py · 7 Protocols · Registry · Config │
└─────────────────────────────────────────────────────────────────────────┘
```

---

## 3. 7개 핵심 포트 계약 (Hexagonal Boundary)

| # | 포트 (`Protocol`) | 위치 | 역할 | 주요 구현 트랙 |
|---|---|---|---|---|
| 1 | `SourceConnector` | `sources/base.py` | 외부 원천에서 `RawDocument` 스트림 수집 (`fetch`, 선택 `ReportsExpected`) | T2 (`fixtures`는 T1 제공) |
| 2 | `AttachmentParser` | `parsers/base.py` | PPTX/DOCX/XLSX 파일을 안전한 `ParsedAttachment` + `locator`로 변환 | T2 |
| 3 | `Stage` (+ `Pipeline`) | `pipeline/base.py` | `KnowledgeItem`을 순차 변환 (`normalize`, `attachments`, `pii`, `enrich`, `chunk`, `link`) | T2 · T3 |
| 4 | `Enricher` | `llm/base.py` | `KnowledgeItem` → `Enrichment`(요약, 엔티티, FAQ, 최신성) | T3 |
| 5 | `Embedder` | `embed/base.py` | 텍스트 시퀀스 → 고정 차원 벡터 (`check_vectors` 불변식 포함) | T4 |
| 6 | `KnowledgeStore` | `store/base.py` | `KnowledgeItem` 및 청크 저장·삭제·하이브리드 검색 | T4 |
| 7 | `Sink` | `sinks/base.py` | 처리된 항목을 Git 위키 등 최종 저장소로 발행 | T3 |

### 도메인 계약 요약
- `RawDocument`: 수집기의 표준 출력 (`source`, `external_id`, `title`, `body`, `content_format`, `labels`, `metadata`, `content_hash`).
- `KnowledgeItem`: 파이프라인을 통과하는 핵심 단위 (`layer`, `body_markdown`, `enrichment`, `chunks`, `relations`, `notes`, `extras`).
- `WikiPage` / `WikiPatch` / `WikiChangePlan`: Git 위키 정본 및 변경 계획 모델. `path`가 `candidates/`로 시작하면 자동으로 `verification_status = "unverified_candidate"`가 강제된다.

---

## 4. 핵심 데이터 및 상태 흐름

### 4.1 수집 → 정제 → 위키 격리 흐름 (Sync Pipeline)
1. **Acquire (T2)**: `SourceConnector.fetch(FetchRequest)`로 증분 문서 스트림 확보 + 누락 문서 검증(`ReportsExpected`).
2. **Normalize & Parse (T2)**: HTML/Storage → Markdown 정규화, 첨부 Office 파일은 격리 워커에서 파싱해 `locator`(슬라이드/시트/셀) 기록.
3. **PII Gate (T2)**: `PiiStage`가 본문·첨부의 이메일/전화/토큰/시크릿을 마스킹(`mask`/`redact`). **LLM 단계 이전에 반드시 실행**.
4. **Enrich · Chunk · Link (T3)**: `Enricher`(Heuristic / Claude / OpenAI / vLLM)로 요약·엔티티 추출 후 청킹·관계 링크 생성.
5. **Store & Sink (T3 · T4)**: `KnowledgeStore.upsert()`로 검색 인덱스 갱신, `GitWikiSink`가 `candidates/` 경로에 `unverified_candidate` 초안 커밋.

### 4.2 지식 생명주기 (Knowledge Lifecycle State Machine)
- `unverified_candidate` (AI 컴파일 초안, `candidates/`)
  - → 인간 리뷰어 승인 + `WikiValidator` 통과 + 1차 원본 출처 확인 → **`verified`** (정본 승격)
  - → 인간 리뷰어 반려 → **`archived`** (또는 삭제/보류)
- `verified`
  - → 연결된 문서 버전 변경 또는 Perforce CL/파일 리비전 변경 감지 → **`stale`**
  - → 설계서 vs 코드 불일치 또는 리뷰어 충돌 플래그 → **`needs-review`**
  - → 재검증 완료 및 승인 → **`verified`** (갱신)
  - → 기능 종료/대체 → **`deprecated`** → **`archived`**

### 4.3 질의 · 원본 교차 검증 흐름 (Query & SoT Verification)
1. 사용자(CLI / Web / IDE MCP)가 질문 입력.
2. Pre-Router(T6)가 적합한 Skill(`feature-analysis`, `source-code-analysis`, `knowledge-validation` 등) 또는 기본 거버넌스 워크플로를 선택.
3. `kb_search`(T4)로 `verified` 위키와 원천 문서 후보를 Top-K 조회.
4. 코드 동작·불일치 확인이 필요하면 읽기 전용 `code_search` / `p4_changes` / `p4_describe` / `p4_filelog`(T4)로 L0 원본을 직접 대조.
5. 출력은 반드시 **`[Fact]`(출처 필수) / `[Conflict]` / `[Hypothesis]` / `[Unknown]` / `References`** 구조로 반환.

---

## 5. 실용 보안 & 비용 가드레일

| 영역 | 통제 수단 | 담당 |
|---|---|---|
| **PII / 시크릿 보호** | LLM 호출 전 `PiiStage` 필수 통과, `.env`/시크릿 파일 커밋 차단 | T1 · T2 |
| **Office 첨부 안전성** | 매크로 미실행, 서브프로세스 격리, 파일 크기·압축비(ZIP bomb)·엔트리 수·경로 이탈(`../`) 상한 검증 | T2 |
| **Perforce / 원본 보호** | `shell=False` 배열 실행, 읽기 명령 화이트리스트(`changes`/`describe`/`filelog`/`print`/`files`), `-o`/`rsh:` 등 위험 플래그 차단 | T4 |
| **Web & 원격 MCP 인증** | 변경 요청 인증 + Origin/CSRF 검증, 외부 바인딩 시 HTTPS(Web) / Bearer 토큰(MCP) 강제 | T4 · T5 |
| **LLM 비용 & 컨텍스트 예산** | `max_budget_usd`, `max_concurrency`, `max_body_chars` 제한, vLLM 64K 기준 입력 60~65% 예산 관리, 초과 시 무음 절단 대신 `EnrichmentSkipped` | T1 · T3 · T6 |

---

## 6. 초기 아키텍처 결정 안건 (ADR 후보 — 팀 합의 대상)

- **ADR-001**: 검색 저장소 1차 엔진 — SQLite FTS5 + 로컬 벡터 테이블(`sqlite-hybrid`)로 시작해 무설치 운영 vs 외부 벡터 DB 도입 시점
- **ADR-002**: 기본 임베딩 전략 — 오프라인 해시/경량 로컬 임베딩(개발) + 클라우드/사내 임베딩 모델(운영) 조합
- **ADR-003**: Git 위키 승격 워크플로 — Web HITL 원클릭 커밋 vs 자동 PR 생성 후 Git 리뷰 머지
- **ADR-004**: LLM 라우팅 기준 — 작업 유형(대량 배치 컴파일 vs 실시간 Q&A vs 코드 교차 검증)별 클라우드 API / 사내 vLLM 매핑
- **ADR-005**: Confluence 연동 프로토콜 — 사내 토큰 직접 REST 호출 vs 외부 스크립트(`skill-script`) 어댑터 우선

---

## 7. 패키지 구조 & 트랙 소유권 매핑

```text
src/knowledge_agent/
├── domain/          # [T1] Zero-I/O 핵심 도메인 모델
├── wiki/            # [T1: models.py] [T3: compiler, validator, git_repo, lint, stale]
├── sources/         # [T1: base.py, fixtures.py] [T2: confluence, skill_script, metadata]
├── parsers/         # [T1: base.py] [T2: pptx, docx, xlsx, security, sandbox]
├── pipeline/        # [T1: base.py] [T2: normalize, attachments, pii] [T3: enrich, chunk, link]
├── llm/             # [T1: base.py] [T3: heuristic, claude, openai_compat]
├── embed/           # [T1: base.py] [T4: hashing, openai_compat, local]
├── store/           # [T1: base.py] [T4: sqlite, hybrid, vector]
├── sinks/           # [T1: base.py] [T3: git_wiki, markdown]
├── tools/           # [T4] code_search, p4_readonly, log_inspect
├── serve/           # [T4: mcp_server.py] [T6: evaluate.py, ablation.py]
├── web/             # [T5] FastAPI app, API routes, review/chat/ops UI
├── ops/             # [T5] cost ledger, scheduler, health/metrics
├── skills/          # [T6] loader, router, progressive disclosure
└── commands/        # [각 트랙] CLI 서브커맨드 자동 발견 모듈
```
