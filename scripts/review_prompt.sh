#!/usr/bin/env bash
set -euo pipefail

# Generate a read-only cross-model adversarial review prompt for a track PR.
# Usage: scripts/review_prompt.sh <t1|t2|t3|t4|t5|t6> [base_branch]

TRACK="${1:-}"
BASE="${2:-main}"

case "$TRACK" in
  t1|t2|t3|t4|t5|t6) ;;
  *)
    echo "Usage: scripts/review_prompt.sh <t1|t2|t3|t4|t5|t6> [base_branch]" >&2
    exit 1
    ;;
esac

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"

CHANGED_FILES="$(git diff --name-only "$BASE...HEAD" 2>/dev/null || git status --porcelain | awk '{print $2}')"

# Check forbidden shared-file edits for T2..T6
SHARED_VIOLATIONS=""
if [ "$TRACK" != "t1" ]; then
  while IFS= read -r f; do
    [ -z "$f" ] && continue
    case "$f" in
      AGENTS.md|CLAUDE.md|pyproject.toml|uv.lock|Makefile|README.md|\
      config/knowledge-agent.example.toml|\
      src/knowledge_agent/domain/models.py|\
      src/knowledge_agent/wiki/models.py|\
      src/knowledge_agent/config.py|\
      src/knowledge_agent/registry.py|\
      src/knowledge_agent/cli.py|\
      src/knowledge_agent/app.py|\
      src/knowledge_agent/state.py|\
      src/knowledge_agent/*/base.py)
        SHARED_VIOLATIONS="${SHARED_VIOLATIONS}- ${f}\n"
        ;;
    esac
  done <<< "$CHANGED_FILES"
fi

cat <<EOF
=====================================================================
[교차 적대적 리뷰 프롬프트 — 다른 모델/세션(읽기 전용)에 붙여넣으세요]
=====================================================================

너는 Knowledge Agent 프로젝트의 **독립 시니어 보안·아키텍처 리뷰어**다.
코드를 직접 수정하지 말고(읽기 전용), 트랙 [${TRACK}]의 변경사항을 적대적 관점으로 검증해라.

먼저 아래 기준 문서를 읽어라:
1. AGENTS.md
2. docs/design-hld.md
3. docs/tracks/${TRACK}-*.md

점검 체크리스트 (하나라도 위반 시 BLOCKER 또는 MAJOR로 분류):
1. [소유권] T2~T6가 T1 공유 파일(AGENTS.md, pyproject.toml, config.py, registry.py, domain/models.py, wiki/models.py, */base.py)을 직접 수정하지 않았는가?
2. [보안·신뢰 불변식]
   - LLM 호출 전 PII 마스킹 우회 경로가 없는가?
   - AI 컴파일러가 verified 위키를 직접 덮어쓰지 않고 candidates/(unverified_candidate)만 쓰는가?
   - Perforce가 shell=False + 읽기 화이트리스트 + 위험 플래그(-o, rsh:) 차단을 지키는가?
   - Office 파서가 ZIP bomb / 경로 이탈(../) / 크기 상한 / 매크로 차단을 지키는가?
   - Web 변경 API 인증 + Origin/CSRF 검증 및 원격 MCP Bearer 인증이 빠지지 않았는가?
3. [실패 격리 & 무음 절단 금지] 단일 문서/첨부 실패가 전체 배치를 깨지 않으며, 긴 본문을 임의로 자르지 않고 스킵(StageSkipped/EnrichmentSkipped)하는가?
4. [테스트 품질] 100% 오프라인으로 실행 가능하며, 테스트를 통과시키기 위해 보안/검증을 완화한 흔적이 없는가?
5. [Lazy Import] 무거운 외부 라이브러리가 모듈 최상단에 import되지 않았는가?

출력 형식:
- 심각도별 이슈 목록: [BLOCKER] / [MAJOR] / [MINOR] / [NIT] (파일:라인 + 재현 시나리오 + 수정 방향)
- 최종 판정: APPROVE (BLOCKER/MAJOR 0건) 또는 REQUEST_CHANGES

--- 변경된 파일 목록 (vs ${BASE}) ---
${CHANGED_FILES:-"(커밋된 변경 없음 — git diff를 확인하세요)"}
EOF

if [ -n "$SHARED_VIOLATIONS" ]; then
  echo ""
  echo "⚠️  [자동 감지 경고] ${TRACK}에서 공유 파일 수정이 감지되었습니다:"
  printf "%b" "$SHARED_VIOLATIONS"
  echo "→ AGENTS.md 규칙에 따라 되돌리고 트랙 노트의 '## 통합 요청'에 기록하세요."
fi

echo ""
echo "--- diff 통계 (vs ${BASE}) ---"
git diff --stat "$BASE...HEAD" 2>/dev/null || git status --short
