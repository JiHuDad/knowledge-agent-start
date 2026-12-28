# CLAUDE.md — Working Notes

모든 공통 규칙은 루트의 [`AGENTS.md`](AGENTS.md)를 따릅니다. 작업 시작 전 반드시 아래 순서로 확인하세요.

1. `AGENTS.md` — 파일 소유권, 공유 파일 보호, 확장 지점, 보안 불변식
2. `docs/tracks/<내-트랙>.md` — 내 트랙의 미션, 소유 디렉터리, 인터페이스 계약, 완료 기준
3. `docs/design-hld.md` — 상위 아키텍처 및 경계 규칙

## 필수 검증 명령
```bash
uv run pytest -q
uv run ruff check src tests
```

## 핵심 원칙 요약
- Core(`domain/`, `*/base.py`, `registry.py`)는 외부 SDK/DB를 직접 import하지 않는다.
- 공유 파일 수정이 필요하면 직접 고치지 말고 `docs/tracks/<내-트랙>.md`의 `## 통합 요청`에 적는다.
- LLM은 Hybrid(클라우드 API 또는 사내 vLLM)를 포트 어댑터로 교체 가능하게 구현한다.
- 모든 테스트는 오프라인(`fixtures` / mock)으로 통과해야 한다.
