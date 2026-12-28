# Knowledge Agent — Team Starter Repository

5~6명 팀이 **병렬 AI 코딩 에이전트(Claude Code · OpenCode · Codex · Cursor 등)**와 함께 Knowledge Agent를 처음부터 설계·구현하기 위한 **스타터 레포지토리**입니다.

- 🎨 **팀 킥오프 브리핑 (요구사항 + 상위 설계 + 17개 다이어그램)**: `open kickoff/index.html`
- 📋 **요구사항 초안 (PRD)**: [docs/prd.md](docs/prd.md)
- 📐 **상위 설계서 (HLD)**: [docs/design-hld.md](docs/design-hld.md)
- 🧭 **병렬 AI 개발 가이드**: [docs/parallel-guide.md](docs/parallel-guide.md)
- 📜 **전 에이전트 공통 룰**: [AGENTS.md](AGENTS.md)

---

## 빠른 시작

```bash
uv sync --extra dev
cp config/knowledge-agent.example.toml knowledge-agent.toml
cp .env.example .env

# Day-1 계약 & 스모크 테스트 확인
uv run pytest -q
uv run ruff check src tests

# 킥오프 브리핑 열기 (브라우저)
open kickoff/index.html
```

---

## 5~6명 팀 트랙 구성

| 트랙 | 담당 영역 | 브리프 & AI 프롬프트 | 주요 소유 경로 |
|---|---|---|---|
| **T1** | 코어 아키텍처 · 보안 · 통합 리드 | [docs/tracks/t1-core.md](docs/tracks/t1-core.md) | `domain/`, `config.py`, `registry.py`, `app.py`, `state.py`, `AGENTS.md` |
| **T2** | 원천 수집 · Office 첨부 파싱 · PII | [docs/tracks/t2-acquisition.md](docs/tracks/t2-acquisition.md) | `sources/*`, `parsers/*`, `pipeline/{normalize,attachments,pii}.py` |
| **T3** | LLM 어댑터 · Git 위키 컴파일 · Lifecycle | [docs/tracks/t3-knowledge-wiki.md](docs/tracks/t3-knowledge-wiki.md) | `llm/*`, `wiki/*`, `sinks/*`, `pipeline/{enrich,chunk,link}.py` |
| **T4** | 하이브리드 검색 · MCP · 원본(P4/코드) 툴 | [docs/tracks/t4-retrieval-sot.md](docs/tracks/t4-retrieval-sot.md) | `store/*`, `embed/*`, `tools/*`, `serve/mcp_server.py` |
| **T5** | 통합 웹 콘솔 · HITL 승인 · 운영 관제 | [docs/tracks/t5-web-ops.md](docs/tracks/t5-web-ops.md) | `web/*`, `ops/*` |
| **T6** | Agent Skills · Pre-Router · 정량 평가 | [docs/tracks/t6-skills-eval.md](docs/tracks/t6-skills-eval.md) | `.agents/skills/*`, `skills/*`, `serve/{evaluate,ablation}.py`, `evaluations/` |

---

## 병렬 개발 워크플로

```bash
# 1) 트랙별 worktree/브랜치 생성 (또는 본인 트랙 브랜치 체크아웃)
scripts/tracks.sh up

# 2) 내 트랙의 AI 에이전트 시작 프롬프트 출력 (복사해서 에이전트에 전달)
scripts/tracks.sh prompt t2

# 3) 작업 상태 확인
scripts/tracks.sh status

# 4) PR 전 교차 적대적 리뷰용 프롬프트 + diff 생성
scripts/review_prompt.sh t2
```
