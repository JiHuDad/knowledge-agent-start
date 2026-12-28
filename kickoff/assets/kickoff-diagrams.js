/* 14 Clean Light-Mode Offline SVG Diagrams for Team Kickoff (PRD + HLD Blueprint).
 * Pure forward-looking architecture & requirements — zero references to existing implementation details. */
(() => {
  "use strict";

  const esc = (s) =>
    String(s ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");

  /* Strict 3-color semantic palette (calm engineering blueprint — no rainbow clutter):
   * - neutral (slate/teal/purple): standard components, actors, external systems
   * - blue (blue/green):           core target system, primary flow, verified state
   * - amber:                       security/PII guards, review gates, pain points, warnings
   */
  const NEUTRAL = { fill: "#ffffff", stroke: "#cbd5e1", text: "#334155", zoneFill: "#f8fafc", arrow: "slate" };
  const FOCUS   = { fill: "#eff6ff", stroke: "#3b82f6", text: "#1d4ed8", zoneFill: "#f8fbff", arrow: "blue" };
  const GUARD   = { fill: "#fffbeb", stroke: "#d97706", text: "#b45309", zoneFill: "#fffdf7", arrow: "amber" };

  const PALETTE = {
    slate:  NEUTRAL,
    teal:   NEUTRAL,
    purple: NEUTRAL,
    blue:   FOCUS,
    green:  FOCUS,
    amber:  GUARD,
  };

  const DEFS = `
    <defs>
      <marker id="arr-blue" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
        <path d="M1,1.5 L8.5,5 L1,8.5 z" fill="#3b82f6"/>
      </marker>
      <marker id="arr-amber" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
        <path d="M1,1.5 L8.5,5 L1,8.5 z" fill="#d97706"/>
      </marker>
      <marker id="arr-slate" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="6.5" markerHeight="6.5" orient="auto-start-reverse">
        <path d="M1,1.5 L8.5,5 L1,8.5 z" fill="#64748b"/>
      </marker>
      <marker id="open-blue" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M1.5,1.5 L8.5,5 L1.5,8.5" fill="none" stroke="#3b82f6" stroke-width="1.6"/>
      </marker>
      <marker id="open-slate" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M1.5,1.5 L8.5,5 L1.5,8.5" fill="none" stroke="#64748b" stroke-width="1.6"/>
      </marker>
      <marker id="open-amber" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
        <path d="M1.5,1.5 L8.5,5 L1.5,8.5" fill="none" stroke="#d97706" stroke-width="1.6"/>
      </marker>
      <marker id="comp-blue" viewBox="0 0 14 10" refX="1" refY="5" markerWidth="11" markerHeight="8" orient="auto">
        <path d="M1,5 L7,1 L13,5 L7,9 Z" fill="#2563eb"/>
      </marker>
      <marker id="aggr-teal" viewBox="0 0 14 10" refX="1" refY="5" markerWidth="11" markerHeight="8" orient="auto">
        <path d="M1,5 L7,1 L13,5 L7,9 Z" fill="#ffffff" stroke="#475569" stroke-width="1.5"/>
      </marker>
    </defs>`;

  let seq = 0;
  const wrap = (w, h, title, body) => {
    const p = `lk${++seq}_`;
    const raw = `<svg class="diag-svg" viewBox="0 0 ${w} ${h}" role="img" aria-label="${esc(title)}">${DEFS}${body}</svg>`;
    return raw
      .replace(/id="((?:arr|open|comp|aggr)-[a-z]+)"/g, (_, id) => `id="${p}${id}"`)
      .replace(/url\(#((?:arr|open|comp|aggr)-[a-z]+)\)/g, (_, id) => `url(#${p}${id})`);
  };

  const box = (x, y, w, h, title, sub = "", { tone = "blue", badge = "", dashed = false } = {}) => {
    const c = PALETTE[tone] || NEUTRAL;
    const lines = Array.isArray(sub) ? sub : (sub ? [sub] : []);
    const lineGap = lines.length >= 4 ? 13 : 14;
    const titleGap = lines.length >= 3 ? 14 : 15;
    const blockH = lines.length ? (titleGap + (lines.length - 1) * lineGap) : 0;
    const titleY = lines.length
      ? Math.round(y + Math.max(17, (h - blockH) / 2 + 3))
      : Math.round(y + h / 2 + 4);
    const bw = badge ? badge.length * 6.2 + 12 : 0;
    return `<g>
      <rect x="${x}" y="${y}" width="${w}" height="${h}" rx="10" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.4" ${dashed ? 'stroke-dasharray="5 4"' : ""}/>
      ${badge ? `<rect x="${x + w - bw - 8}" y="${y + 6}" width="${bw}" height="16" rx="5" fill="#ffffff" stroke="${c.stroke}" stroke-width="0.9"/><text x="${x + w - 14}" y="${y + 17.5}" text-anchor="end" class="dg-badge" fill="${c.text}">${esc(badge)}</text>` : ""}
      <text x="${x + 12}" y="${titleY}" class="dg-title">${esc(title)}</text>
      ${lines.map((l, i) => `<text x="${x + 12}" y="${titleY + titleGap + i * lineGap}" class="dg-sub">${esc(l)}</text>`).join("")}
    </g>`;
  };

  const zone = (x, y, w, h, label, { tone = "slate", dashed = true } = {}) => {
    const c = PALETTE[tone] || PALETTE.slate;
    return `<g>
      <rect x="${x}" y="${y}" width="${w}" height="${h}" rx="13" fill="${c.zoneFill}" stroke="${c.stroke}" stroke-width="1.3" ${dashed ? 'stroke-dasharray="6 5"' : ""}/>
      <text x="${x + 14}" y="${y + 20}" class="dg-zone-lbl" fill="${c.text}">${esc(label)}</text>
    </g>`;
  };

  const arrow = (d, { tone = "slate", dashed = false, label = "", lx = 0, ly = 0 } = {}) => {
    const c = PALETTE[tone] || NEUTRAL;
    const strokeCol = c.arrow === "slate" ? "#64748b" : c.stroke;
    return `<g>
      <path d="${d}" fill="none" stroke="${strokeCol}" stroke-width="1.6" ${dashed ? 'stroke-dasharray="5 4"' : ""} marker-end="url(#arr-${c.arrow})"/>
      ${label ? `<text x="${lx}" y="${ly}" text-anchor="middle" class="dg-elbl" fill="${c.text}">${esc(label)}</text>` : ""}
    </g>`;
  };

  // 1. AS-IS vs TO-BE
  function vision() {
    return wrap(1120, 322, "AS-IS vs TO-BE 비전 전환도", [
      zone(16, 16, 480, 290, "AS-IS · 지금 우리가 겪는 문제", { tone: "amber" }),
      box(34, 52, 444, 54, "문서·첨부·코드·로그가 제각각 분산", ["Confluence · PPTX/DOCX/XLSX · Perforce CL · 장애 로그를 매번 수작업 추적"], { tone: "amber", badge: "PAIN 1" }),
      box(34, 118, 444, 54, "단순 검색 / 챗봇은 신뢰하기 어려움", ["오래된 문서 인용, 근거 없는 추측, 설계서와 실제 코드의 불일치 미탐지"], { tone: "amber", badge: "PAIN 2" }),
      box(34, 184, 444, 54, "분석 노하우가 개인 머릿속에만 존재", ["반복되는 Feature/장애 분석, 문서를 프롬프트에 다 넣으면 컨텍스트 폭발"], { tone: "amber", badge: "PAIN 3" }),
      box(34, 250, 444, 42, "비용·품질 트레이드오프 & 모델 종속", ["단일 LLM에 종속되면 비용 급증·모델 교체 불가·성능 비교 어려움"], { tone: "slate", badge: "PAIN 4" }),

      `<rect x="514" y="122" width="92" height="76" rx="12" fill="#eff6ff" stroke="#2563eb" stroke-width="1.8"/>`,
      `<text x="560" y="154" text-anchor="middle" class="dg-title" fill="#1d4ed8">Knowledge</text>`,
      `<text x="560" y="172" text-anchor="middle" class="dg-sub">Agent</text>`,
      `<text x="560" y="186" text-anchor="middle" class="dg-badge" fill="#2563eb">HYBRID</text>`,
      arrow("M496,160 L514,160", { tone: "blue" }),
      arrow("M606,160 L624,160", { tone: "green" }),

      zone(624, 16, 480, 290, "TO-BE · 우리가 함께 만들 시스템", { tone: "green", dashed: false }),
      box(642, 52, 444, 54, "검증된 Git 위키 + 고속 검색 DB", ["표준 Markdown 정본 · 초안 격리 · 인간 승인 · 변경 시 노후 자동 표시"], { tone: "green", badge: "GOAL 1" }),
      box(642, 118, 444, 54, "재사용 가능한 업무 절차 (Agent Skills)", ["표준 Skill 절차 + 3단계 점진적 로딩으로 필요한 지식만 정확히 투입"], { tone: "teal", badge: "GOAL 2" }),
      box(642, 184, 444, 54, "원본 근거(SoT) 교차 검증 & 사실/추론 분리", ["설계 의도(문서) vs 실제 동작(Perforce 코드/CL) 비교 + 클릭 출처 필수"], { tone: "blue", badge: "GOAL 3" }),
      box(642, 250, 444, 42, "모델 비종속(로컬·클라우드 병행) + 정량 평가", ["클라우드 LLM · 사내 GPU(vLLM) 자유 선택 + 5-구성(C0~C4) 비교 평가"], { tone: "purple", badge: "GOAL 4" }),
    ].join(""));
  }

  // 2. Scope Boundary
  function scope() {
    return wrap(1120, 306, "프로젝트 범위 경계도", [
      zone(16, 16, 620, 274, "IN-SCOPE · 우리가 이번에 해결할 범위", { tone: "green", dashed: false }),
      box(36, 52, 282, 64, "1. 지식 수집 · 정제 · 첨부 파싱", ["Confluence + Office(PPTX·DOCX·XLSX)", "PII 마스킹 후 위키 초안 생성"], { tone: "green" }),
      box(334, 52, 282, 64, "2. 이중 계층 검색 & MCP 제공", ["위키 우선 + 원천/첨부 드릴다운 검색", "OpenCode 등 사내 에이전트 연동"], { tone: "teal" }),
      box(36, 130, 282, 64, "3. 업무별 Skill & 원본 대조", ["Feature·코드·수집·검증 핵심 4종 Skill", "Perforce CL·코드·로그 읽기 전용 조회"], { tone: "blue" }),
      box(334, 130, 282, 64, "4. 인간 승인 게이트 & 정량 평가", ["웹 콘솔 diff 승인 · 변경 시 노후 감지", "5-구성 비교 평가(Base ~ Full Agent)"], { tone: "purple" }),
      box(36, 208, 580, 64, "5. LLM · Agent Harness 비종속성 (Hybrid 지원)", ["클라우드 LLM(Claude/OpenAI)과 사내 GPU(vLLM)를 설정으로 교체 · OpenCode/Claude Code 표준 호환"], { tone: "blue", badge: "핵심 설계" }),

      zone(662, 16, 442, 274, "NON-GOALS · 의도적으로 하지 않을 것", { tone: "amber" }),
      box(682, 52, 402, 48, "✕ 코드·Perforce 자동 수정/커밋 금지", ["모든 코드·VCS 도구는 읽기 전용(Read-Only)만 제공"], { tone: "slate", dashed: true }),
      box(682, 110, 402, 48, "✕ 검증 없는 지식의 자동 정본 반영 금지", ["AI 분석 초안은 반드시 격리 후 인간 승인을 거쳐 승격"], { tone: "slate", dashed: true }),
      box(682, 168, 402, 48, "✕ 자체 Skill 엔진 / 과도한 Multi-Agent 금지", ["OpenCode·Claude의 표준 Skill 로딩 기능을 재사용"], { tone: "slate", dashed: true }),
      box(682, 226, 402, 48, "✕ 초기부터 무거운 분산/그래프 DB 도입 금지", ["Git + SQLite로 단순하게 시작하고 포트로 교체 가능하게 설계"], { tone: "slate", dashed: true }),
    ].join(""));
  }

  // 3. Personas & Everyday Story Flows (Plain Korean, spacious 4-column grid, zero jargon)
  function personas() {
    const cols = [
      { x: 164, w: 214, label: "① 겪는 상황" },
      { x: 406, w: 214, label: "② 하는 행동" },
      { x: 648, w: 214, label: "③ 시스템이 하는 일" },
      { x: 890, w: 214, label: "④ 얻는 결과" },
    ];
    const header = cols.map((c) => `
      <rect x="${c.x}" y="12" width="${c.w}" height="28" rx="7" fill="#f1f5f9" stroke="#cbd5e1"/>
      <text x="${c.x + c.w / 2}" y="30" text-anchor="middle" class="dg-title" style="font-size:12px;fill:#334155">${esc(c.label)}</text>
    `).join("");

    const rows = [
      {
        who: "개발자", role: "기능 · 버그 분석",
        s1: ["설계서와 코드가 다름", "누가 언제 고쳤는지 불명확"],
        s2: ["에이전트에게 질문", "기능명·브랜치 지정"],
        s3: ["문서 · 코드 · CL 대조", "서로 다른 부분 자동 확인"],
        s4: ["차이점 + 근거 링크", "설계서·코드 위치 함께 제시"],
        t3: "blue", t4: "blue",
      },
      {
        who: "신규 입사자", role: "온보딩 · 문서 찾기",
        s1: ["비슷한 문서가 너무 많음", "핵심은 PPT 첨부에 숨어있음"],
        s2: ["웹에서 키워드 검색", "배포·운영 절차 질문"],
        s3: ["검증된 최신 요약 우선", "PPT 슬라이드 위치 연결"],
        s4: ["신뢰할 최신 안내", "오래된 문서는 주의 표시"],
        t3: "blue", t4: "blue",
      },
      {
        who: "테크 리드", role: "지식 품질 · 승인",
        s1: ["AI 오답이 그대로", "정식 문서에 올라갈까 우려"],
        s2: ["검토 대기함 열기", "변경 전후 Diff 확인"],
        s3: ["원본 근거 자동 검증", "리뷰어 승인 전까지 격리"],
        s4: ["검증된 정식 지식", "팀 위키에 안전하게 반영"],
        t3: "amber", t4: "blue",
      },
      {
        who: "운영 담당자", role: "자동 갱신 · 평가",
        s1: ["문서·코드가 매일 바뀜", "수동 관리와 품질 확인 한계"],
        s2: ["야간 자동 실행 등록", "대표 질문 테스트 실행"],
        s3: ["변경분만 자동 수집", "코드 변경 시 재확인 표시"],
        s4: ["항상 최신 상태 유지", "품질 변화 수치 리포트"],
        t3: "amber", t4: "blue",
      },
    ];

    const body = rows.map((r, i) => {
      const y = 54 + i * 86;
      const cy = y + 32;
      return [
        `<rect x="16" y="${y}" width="132" height="64" rx="10" fill="#f8fafc" stroke="#cbd5e1" stroke-width="1.3"/>`,
        `<text x="82" y="${y + 28}" text-anchor="middle" class="dg-title">${esc(r.who)}</text>`,
        `<text x="82" y="${y + 46}" text-anchor="middle" class="dg-sub">${esc(r.role)}</text>`,

        box(164, y, 214, 64, r.s1[0], r.s1[1], { tone: "slate" }),
        box(406, y, 214, 64, r.s2[0], r.s2[1], { tone: "slate" }),
        box(648, y, 214, 64, r.s3[0], r.s3[1], { tone: r.t3 }),
        box(890, y, 214, 64, r.s4[0], r.s4[1], { tone: r.t4 }),

        arrow(`M378,${cy} L406,${cy}`, { tone: "slate" }),
        arrow(`M620,${cy} L648,${cy}`, { tone: r.t3 }),
        arrow(`M862,${cy} L890,${cy}`, { tone: "blue" }),
      ].join("");
    }).join("");

    return wrap(1120, 404, "4대 사용자별 일상 스토리 흐름도", header + body);
  }

  // 4. Requirements -> Target Architecture -> Acceptance Criteria
  function reqToArch() {
    return wrap(1120, 376, "요구사항에서 목표 아키텍처 및 완료 기준까지의 연결도", [
      zone(16, 16, 320, 344, "요구사항 4대 기둥 (What)", { tone: "purple" }),
      box(34, 52, 284, 62, "FR-1 · 거버넌스 & 업무 Skill", ["전 에이전트 공통 정책 상시 적용", "3단계 점진 로딩 · 핵심 4종 Skill"], { tone: "purple" }),
      box(34, 128, 284, 62, "FR-2 · 안전한 수집 & 원본 조회", ["Confluence + Office 첨부 파싱", "PII 마스킹 · P4/코드/로그 RO 조회"], { tone: "amber" }),
      box(34, 204, 284, 62, "FR-3 · 지식 정본 & 오염 방지", ["Git 표준 위키 + 이중 계층 검색", "초안 격리 · 인간 승인 · 자동 노후화"], { tone: "green" }),
      box(34, 280, 284, 62, "FR-4 · 평가 · 웹 콘솔 · 멀티 LLM", ["5-구성 정량 평가(11대 지표)", "웹 콘솔 · MCP · 클라우드/로컬 LLM"], { tone: "teal" }),

      zone(384, 16, 352, 344, "설계해야 할 아키텍처 영역 (How)", { tone: "blue", dashed: false }),
      box(402, 52, 316, 62, "Governance & Skill 영역", ["공통 정책 문서 + 스키마 검증", "규칙 기반 Pre-Router & 안전 Fallback"], { tone: "purple" }),
      box(402, 128, 316, 62, "Ingestion & SoT 어댑터 영역", ["커넥터 · 격리 파서 · PII 파이프라인", "읽기 전용 Perforce/코드/로그 래퍼"], { tone: "amber" }),
      box(402, 204, 316, 62, "Knowledge & Storage 영역", ["기존 지식 참조형 위키 컴파일러", "Git 정본 + SQLite(FTS5+Vector) + Outbox"], { tone: "green" }),
      box(402, 280, 316, 62, "Serving, Security & Eval 영역", ["멀티 LLM 어댑터 · PII/인증 가드", "통합 웹 콘솔 · RO MCP · Ablation 러너"], { tone: "teal" }),

      zone(784, 16, 320, 344, "우리가 합의할 완료 기준 (Verify)", { tone: "green" }),
      box(802, 52, 284, 62, "AC-1 · AC-2 · AC-3", ["Skill 꺼도 정책 준수 · L1≤150 tok", "미활성 Skill/지식 컨텍스트 미로딩"], { tone: "blue" }),
      box(802, 128, 284, 62, "AC-5 · 보안 경계 기준", ["설계-코드 불일치 시 코드 우선 보고", "PII/ZIP bomb/P4 인젝션 차단"], { tone: "blue" }),
      box(802, 204, 284, 62, "AC-4 · 오염 방지 기준", ["미검증 초안 신뢰 검색 제외", "1차 근거 없는 승격 거부 · 변경 시 stale"], { tone: "blue" }),
      box(802, 280, 284, 62, "AC-6 · AC-7 · 정량 품질 기준", ["로컬·클라우드 LLM 교체 동작 검증", "C0(Base) 대비 C4(Full) 개선 수치 입증"], { tone: "green" }),

      arrow("M318,83 L402,83", { tone: "purple" }),
      arrow("M318,159 L402,159", { tone: "amber" }),
      arrow("M318,235 L402,235", { tone: "green" }),
      arrow("M318,311 L402,311", { tone: "teal" }),
      arrow("M718,83 L802,83", { tone: "blue" }),
      arrow("M718,159 L802,159", { tone: "blue" }),
      arrow("M718,235 L802,235", { tone: "blue" }),
      arrow("M718,311 L802,311", { tone: "green" }),
    ].join(""));
  }

  // 5. C4 Context & Containers
  function c4Context() {
    return wrap(1120, 540, "시스템 컨텍스트 및 런타임 경계도 (C4 L1/L2)", [
      box(70, 16, 260, 54, "👤 개발자 / 분석가", ["CLI · OpenCode · 사내 에이전트"], { tone: "purple", badge: "USER" }),
      box(430, 16, 260, 54, "🛡 운영자 / 지식 리뷰어", ["웹 브라우저 (HTTPS · 인증 · CSRF)"], { tone: "purple", badge: "USER" }),
      box(790, 16, 260, 54, "⏱ 정기 스케줄러 (Cron)", ["야간 무인 증분 동기화 · 변경 감시"], { tone: "purple", badge: "SCHED" }),

      zone(20, 102, 1080, 286, "목표 시스템 경계 · Knowledge Agent (사내 호스트)", { tone: "blue", dashed: false }),
      box(44, 134, 232, 68, "MCP 서버 (읽기 전용)", ["OpenCode 등 외부 에이전트 연동", "stdio / IP HTTP (+Bearer 인증)", "지식·P4·코드·로그 조회 제공"], { tone: "teal", badge: "RO" }),
      box(298, 134, 244, 68, "통합 웹 콘솔", ["무빌드 웹 UI + 실시간 관제", "위키 탐색/편집 · 지식 그래프", "후보 승격 & 노후 재검증 Gate"], { tone: "blue", badge: "HTTPS" }),
      box(564, 134, 244, 68, "배치 / CLI 엔진", ["수집 · 정제 · 구조화 · 컴파일", "동시성 제한 · 실패 격리", "5-구성 평가 하니스 실행"], { tone: "blue", badge: "CORE" }),
      box(830, 134, 246, 68, "격리 첨부 파서 워커", ["PPTX · DOCX · XLSX 전용 프로세스", "CPU/메모리/압축비 상한 제한", "악성 파일로부터 메인 프로세스 보호"], { tone: "amber", badge: "ISOLATED" }),

      box(44, 222, 1032, 36, "공통 보안 · 신뢰 경계 가드 (PII·시크릿 마스킹 필수 · 접근 인증/CSRF · 읽기 전용 격리 · 스키마 검증기)", "", { tone: "amber" }),

      box(44, 280, 240, 86, "동기화 상태 DB", ["문서/첨부 해시 증분 상태", "실행 이력 & 성공 커서 보호", "2단계 발행 Outbox 큐"], { tone: "blue", badge: "STATE" }),
      box(306, 280, 250, 86, "이중 계층 검색 DB", ["위키 + 원천/첨부 통합 검색", "키워드(FTS5) + 벡터 하이브리드", "Git 정본에서 언제든 재구축"], { tone: "green", badge: "QUERY DB" }),
      box(578, 280, 250, 86, "지식 정본 Git 저장소", ["표준 Markdown · 상대 링크", "candidates/ 격리 → 정본 승격", "이력 · Diff · 롤백 · 리뷰"], { tone: "green", badge: "GIT SSOT" }),
      box(850, 280, 226, 86, "로컬 스테이징 & 잠금", ["수집 임시 영역(inbox)", "프로세스 중복 실행 방지 잠금", "OS 샌드박스 격리"], { tone: "slate", badge: "LOCAL" }),

      zone(20, 416, 1080, 110, "외부 연동 시스템 (PII 마스킹 완료 데이터 전달 · 읽기 전용 원칙)", { tone: "teal" }),
      box(44, 448, 240, 62, "사내 GPU / vLLM (선택)", ["로컬 LLM(Qwen4 등) · 임베딩", "비용 절감 · 대량 배치 처리"], { tone: "teal", badge: "LOCAL LLM" }),
      box(308, 448, 246, 62, "사내 Confluence", ["사내 수집 스크립트/Skill 경유", "문서 본문 + Office 첨부 수집"], { tone: "blue", badge: "SOURCE" }),
      box(578, 448, 246, 62, "Perforce · 코드 · 로그", ["읽기 전용 조회만 허용", "쓰기/위험 명령 원천 차단"], { tone: "blue", badge: "RO ONLY" }),
      box(848, 448, 228, 62, "클라우드 LLM API (선택)", ["Claude · OpenAI · Voyage", "고난도 추론 · 평가 · Batch API"], { tone: "purple", badge: "CLOUD LLM" }),

      arrow("M180,70 L160,134", { tone: "teal", label: "MCP", lx: 148, ly: 96 }),
      arrow("M240,70 L630,134", { tone: "blue", label: "CLI", lx: 380, ly: 94 }),
      arrow("M560,70 L420,134", { tone: "blue", label: "HTTPS", lx: 520, ly: 96 }),
      arrow("M920,70 L730,134", { tone: "purple", label: "정기 실행", lx: 865, ly: 96 }),
      arrow("M808,168 L830,168", { tone: "amber" }),
      arrow("M164,388 L164,448", { tone: "teal", label: "OpenAI 호환", lx: 206, ly: 414 }),
      arrow("M431,388 L431,448", { tone: "blue", label: "수집", lx: 454, ly: 414 }),
      arrow("M701,388 L701,448", { tone: "blue", label: "읽기 조회", lx: 738, ly: 414 }),
      arrow("M962,388 L962,448", { tone: "purple", label: "HTTPS (PII후)", lx: 1010, ly: 414 }),
    ].join(""));
  }

  // 6. 5-Layer Logical Model
  function fiveLayer() {
    return wrap(1120, 396, "5-Layer 논리 아키텍처 블루프린트", [
      zone(16, 14, 1088, 66, "1. GOVERNANCE LAYER — 모든 에이전트·도구·승격에 상시 적용되는 공통 정책", { tone: "purple", dashed: false }),
      box(32, 38, 244, 32, "정보 신뢰도 우선순위 (SoT > Verified)", "", { tone: "purple" }),
      box(292, 38, 248, 32, "사실 vs 추론 분리 · 출처 강제", "", { tone: "purple" }),
      box(556, 38, 252, 32, "Knowledge 오염 방지 & 승격 규칙", "", { tone: "amber" }),
      box(824, 38, 264, 32, "PII 보호 · 최소 권한 · 자기수정 금지", "", { tone: "amber" }),

      zone(16, 98, 530, 104, "2. SKILL LAYER — 재사용 가능한 기술 업무 절차", { tone: "teal" }),
      box(32, 126, 244, 64, "표준 업무 Skill 패키지", ["L1(요약) → L2(절차) → L3(참고자료)", "Feature · 코드 · 수집 · 검증 4종 우선"], { tone: "teal" }),
      box(290, 126, 242, 64, "결정적 Pre-Router & Fallback", ["명시 지정 → 규칙 매칭 → 기본 절차", "로컬 LLM의 Skill 선택 편차 보완"], { tone: "teal" }),

      zone(574, 98, 530, 104, "5. TOOL & INTERFACE LAYER — 읽기 우선 도구 & UI", { tone: "blue" }),
      box(590, 126, 156, 64, "CLI / 배치", ["동기화 · 검색 · 평가", "재인덱싱 · 린트"], { tone: "blue" }),
      box(760, 126, 162, 64, "통합 웹 콘솔", ["위키 탐색 · 그래프", "HITL 승인/재검증"], { tone: "blue" }),
      box(936, 126, 154, 64, "읽기 전용 MCP", ["외부 에이전트 연동", "KB + 공학 검증 툴"], { tone: "blue" }),

      zone(16, 222, 530, 158, "3. KNOWLEDGE LAYER — 정본 지식 & 고속 검색", { tone: "green" }),
      box(32, 250, 244, 58, "Git 정본 위키 (SSOT)", ["카테고리별 Markdown + 상대 링크", "candidates/ 격리 영역 분리"], { tone: "green" }),
      box(290, 250, 242, 58, "이중 계층 Query DB", ["위키 + 원천/첨부 하이브리드 검색", "Git에서 언제든 완전 재구축"], { tone: "green" }),
      box(32, 318, 500, 48, "지식 Lifecycle & 정량 평가", ["변경 감지 → 자동 stale 표시 → 재검증  |  5-구성(C0~C4) Ablation 품질 검증"], { tone: "purple" }),

      zone(574, 222, 530, 158, "4. SOURCE OF TRUTH LAYER — 최우선 원본 근거", { tone: "amber" }),
      box(590, 250, 244, 58, "승인 설계서 & Office 첨부", ["설계 의도·정책·스펙의 권위 근거", "PPTX·DOCX·XLSX 본문·표 추출"], { tone: "amber" }),
      box(848, 250, 242, 58, "Perforce 코드 · CL · 로그", ["실제 시스템 동작의 권위 근거", "브랜치·리비전·변경 이력 추적"], { tone: "amber" }),
      box(590, 318, 500, 48, "Hybrid LLM 계층 (클라우드 API · 사내 GPU 선택)", ["용도·비용에 맞춰 Claude/OpenAI 또는 사내 vLLM(Qwen4)을 설정으로 전환"], { tone: "teal" }),

      arrow("M546,154 L574,154", { tone: "teal" }),
      arrow("M280,202 L280,222", { tone: "green" }),
      arrow("M836,202 L836,222", { tone: "amber" }),
      arrow("M574,280 L546,280", { tone: "blue", label: "수집/대조", lx: 560, ly: 271 }),
    ].join(""));
  }

  // 7. Hexagonal Ports & Adapters
  function hexagonal() {
    return wrap(1120, 404, "헥사고날 아키텍처 포트 & 어댑터 경계도", [
      zone(20, 16, 246, 372, "외부 진입점 (Driving)", { tone: "purple" }),
      box(36, 52, 214, 62, "CLI / 배치 커맨드", ["동기화 · 평가 · 운영 도구", "모듈 추가만으로 확장"], { tone: "purple" }),
      box(36, 130, 214, 62, "통합 웹 콘솔", ["리뷰어 승인 · 위키 · 그래프", "실시간 관제 UI"], { tone: "purple" }),
      box(36, 208, 214, 62, "MCP 서버", ["OpenCode 등 외부 에이전트", "읽기 전용 인터페이스"], { tone: "purple" }),
      box(36, 286, 214, 62, "평가 하니스", ["5-구성 비교 실행", "회귀 테스트 자동화"], { tone: "purple" }),

      zone(296, 16, 434, 372, "핵심 코어 — 1주차에 계약(Interface) 먼저 고정", { tone: "teal", dashed: false }),
      box(316, 52, 394, 64, "애플리케이션 오케스트레이션", ["설정 검증 · 보안 가드 · 플러그인 조립 · 증분 상태", "구체 어댑터(vLLM/SQLite/Confluence)에 비종속"], { tone: "blue" }),
      box(316, 136, 394, 96, "7개 핵심 포트 계약 (Interfaces / Protocols)", [
        "1. SourceConnector   2. AttachmentParser   3. Stage",
        "4. Enricher          5. WikiCompiler       6. Embedder",
        "7. KnowledgeStore & Sink  →  각 트랙이 독립 구현!"
      ], { tone: "teal", badge: "병렬화의 핵심" }),
      box(366, 256, 294, 112, "순수 도메인 모델 (Zero I/O)", [
        "원천 문서 · 지식 항목 · 구조화 결과",
        "청크 · 관계 · 위키 페이지 · 첨부 결과",
        "외부 SDK/DB 의존성 0 → 단위 테스트 초고속"
      ], { tone: "green", badge: "PURE CORE" }),

      zone(760, 16, 340, 372, "교체 가능한 어댑터 (트랙별 분담)", { tone: "amber" }),
      box(778, 46, 304, 46, "수집 어댑터", ["사내 Confluence 스크립트 · 오프라인 픽스처"], { tone: "amber" }),
      box(778, 102, 304, 46, "첨부 파서 어댑터", ["PPTX · DOCX · XLSX (별도 격리 프로세스)"], { tone: "amber" }),
      box(778, 158, 304, 46, "파이프라인 단계", ["정규화 · 첨부파싱 · PII 마스킹 · 구조화 · 청크 · 링크"], { tone: "blue" }),
      box(778, 214, 304, 46, "LLM & 임베딩 어댑터", ["사내 vLLM(OpenAI 호환) · 오프라인 휴리스틱/해싱"], { tone: "teal" }),
      box(778, 270, 304, 46, "검색 저장소 어댑터", ["SQLite FTS5 + 벡터 하이브리드 (향후 교체 가능)"], { tone: "green" }),
      box(778, 326, 304, 46, "출력 & 원본 조회 어댑터", ["Git 위키 · JSONL · 읽기 전용 P4/코드/로그 툴"], { tone: "green" }),

      arrow("M250,83 L316,83", { tone: "purple" }),
      arrow("M250,161 L316,161", { tone: "purple" }),
      arrow("M250,239 L316,239", { tone: "purple" }),
      arrow("M250,317 L316,184", { tone: "purple" }),
      arrow("M513,116 L513,136", { tone: "teal" }),
      arrow("M513,232 L513,256", { tone: "green" }),
      arrow("M778,69 L710,160", { tone: "amber", dashed: true }),
      arrow("M778,125 L710,172", { tone: "amber", dashed: true }),
      arrow("M778,181 L710,184", { tone: "blue", dashed: true }),
      arrow("M778,237 L710,196", { tone: "teal", dashed: true }),
      arrow("M778,293 L710,208", { tone: "green", dashed: true }),
      arrow("M778,349 L710,220", { tone: "green", dashed: true }),
    ].join(""));
  }

  // 8. Sync + Outbox + HITL Flow
  function syncFlow() {
    return wrap(1120, 336, "지식 수집부터 인간 승인까지의 End-to-End 흐름", [
      zone(16, 14, 1088, 142, "1단계 · 증분 수집 & 안전한 정제 파이프라인 (문서 단위 실패 격리)", { tone: "blue" }),
      box(32, 48, 152, 86, "1. 원천 수집", ["Confluence 문서", "첨부 스테이징", "기대 목록 확인"], { tone: "blue" }),
      box(208, 48, 152, 86, "2. 증분 판정", ["원문+메타+첨부", "실제 해시 비교", "미변경 스킵"], { tone: "teal" }),
      box(384, 48, 166, 86, "3. 정규화·파싱", ["HTML→Markdown", "PPTX/DOCX/XLSX", "별도 프로세스 격리"], { tone: "amber" }),
      box(574, 48, 152, 86, "4. PII 마스킹", ["민감정보·시크릿", "마스킹/삭제 필수", "누락 시 실행 차단"], { tone: "amber", badge: "필수" }),
      box(750, 48, 152, 86, "5. 의미 구조화", ["로컬 vLLM 호출", "요약·주제·FAQ", "거절 시 안전 스킵"], { tone: "purple" }),
      box(926, 48, 162, 86, "6. 분할·저장", ["헤딩 보존 청크", "관계 추출·DB 적재", "발행 대기 마킹"], { tone: "green" }),

      zone(16, 180, 1088, 140, "2단계 · 원자적 위키 초안 발행 & 인간 승인 게이트 (오염 방지)", { tone: "green" }),
      box(32, 214, 186, 84, "7. Outbox 큐 기록", ["크래시 대비 발행 큐", "실패 시 다음 실행에서", "자동 재시도 복구"], { tone: "blue" }),
      box(246, 214, 200, 84, "8. 초안 격리 발행", ["항상 candidates/ 저장", "원본 변경 시 기존 정본은", "자동 stale 표시"], { tone: "amber", badge: "격리" }),
      box(474, 214, 188, 84, "9. 위키 DB 색인", ["Git 커밋 완료 확인 후", "위키 계층 색인 반영", "증분 커서 확정"], { tone: "green" }),
      box(690, 214, 196, 84, "10. 인간 리뷰 승인", ["웹 콘솔 / PR Diff 검토", "1차 원천 대조 + 다이제스트", "자동 스키마 검증"], { tone: "purple", badge: "HITL" }),
      box(914, 214, 174, 84, "11. 정본 지식 반영", ["verified 카테고리 승격", "신뢰 검색·Q&A 노출", "Git 이력 보존"], { tone: "green", badge: "정본" }),

      arrow("M184,91 L208,91", { tone: "blue" }),
      arrow("M360,91 L384,91", { tone: "teal" }),
      arrow("M550,91 L574,91", { tone: "amber" }),
      arrow("M726,91 L750,91", { tone: "amber" }),
      arrow("M902,91 L926,91", { tone: "purple" }),
      arrow("M1007,134 L1007,166 L125,166 L125,214", { tone: "green", label: "누락 검증 통과 후 위키 발행", lx: 560, ly: 160 }),
      arrow("M218,256 L246,256", { tone: "blue" }),
      arrow("M446,256 L474,256", { tone: "amber" }),
      arrow("M662,256 L690,256", { tone: "green" }),
      arrow("M886,256 L914,256", { tone: "purple" }),
    ].join(""));
  }

  // 9. UML 2.5 Sequence Diagram (with Activation Bars + opt/alt Combined Fragments + Open Return Arrows)
  function qaSequence() {
    const actors = [
      { x: 100, label: ":개발자 / OpenCode", tone: "purple" },
      { x: 315, label: ":Pre-Router · Skill", tone: "teal" },
      { x: 545, label: ":Knowledge DB (RO)", tone: "blue" },
      { x: 775, label: ":원본 (P4·코드·로그)", tone: "amber" },
      { x: 1000, label: ":검증기 · 환류 Gate", tone: "green" },
    ];
    const topY = 18, botY = 512;
    const lifelines = actors.map((a) => {
      const c = PALETTE[a.tone];
      return `
        <rect x="${a.x - 86}" y="${topY}" width="172" height="40" rx="6" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.5"/>
        <text x="${a.x}" y="${topY + 24}" text-anchor="middle" class="dg-title" text-decoration="underline">${esc(a.label)}</text>
        <line x1="${a.x}" y1="${topY + 40}" x2="${a.x}" y2="${botY}" stroke="${c.stroke}" stroke-opacity="0.45" stroke-width="1.3" stroke-dasharray="5 5"/>
      `;
    }).join("");

    // UML Activation Bars (Execution Specifications)
    const act = (x, y1, y2, tone) => {
      const c = PALETTE[tone];
      return `<rect x="${x - 6}" y="${y1}" width="12" height="${y2 - y1}" rx="2" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.3"/>`;
    };

    // UML Combined Fragment (pentagon label + frame)
    const frag = (x, y, w, h, kind, guard, tone) => {
      const c = PALETTE[tone];
      const kw = kind.length * 8 + 18;
      return `<g>
        <rect x="${x}" y="${y}" width="${w}" height="${h}" fill="${c.zoneFill}" fill-opacity="0.55" stroke="${c.stroke}" stroke-width="1.2"/>
        <polygon points="${x},${y} ${x + kw},${y} ${x + kw},${y + 16} ${x + kw - 8},${y + 22} ${x},${y + 22}" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.2"/>
        <text x="${x + 8}" y="${y + 15}" class="dg-badge" fill="${c.text}">${esc(kind)}</text>
        <text x="${x + kw + 10}" y="${y + 15}" class="dg-sub" fill="${c.text}" font-weight="600">${esc(guard)}</text>
      </g>`;
    };

    const callMsg = (y, x1, x2, txt, tone = "slate") => {
      const c = PALETTE[tone] || NEUTRAL;
      const strokeCol = c.arrow === "slate" ? "#64748b" : c.stroke;
      const mid = (x1 + x2) / 2;
      const w = txt.length * 7.2 + 24;
      const sx = x1 < x2 ? x1 + 6 : x1 - 6;
      const ex = x1 < x2 ? x2 - 6 : x2 + 6;
      return `
        <path d="M${sx},${y} L${ex},${y}" fill="none" stroke="${strokeCol}" stroke-width="1.6" marker-end="url(#arr-${c.arrow})"/>
        <rect x="${mid - w / 2}" y="${y - 20}" width="${w}" height="17" rx="4" fill="#ffffff"/>
        <text x="${mid}" y="${y - 8}" text-anchor="middle" class="dg-elbl" fill="${c.text}">${esc(txt)}</text>
      `;
    };

    const retMsg = (y, x1, x2, txt, tone = "slate") => {
      const c = PALETTE[tone] || NEUTRAL;
      const strokeCol = c.arrow === "slate" ? "#64748b" : c.stroke;
      const mid = (x1 + x2) / 2;
      const w = txt.length * 7.0 + 24;
      const sx = x1 < x2 ? x1 + 6 : x1 - 6;
      const ex = x1 < x2 ? x2 - 6 : x2 + 6;
      return `
        <path d="M${sx},${y} L${ex},${y}" fill="none" stroke="${strokeCol}" stroke-width="1.5" stroke-dasharray="5 4" marker-end="url(#open-${c.arrow})"/>
        <rect x="${mid - w / 2}" y="${y - 20}" width="${w}" height="17" rx="4" fill="#ffffff"/>
        <text x="${mid}" y="${y - 8}" text-anchor="middle" class="dg-elbl" fill="${c.text}">${esc(txt)}</text>
      `;
    };

    return wrap(1120, 526, "UML 2.5 시퀀스 다이어그램 — 기술 문제 분석 및 인용 검증", [
      lifelines,
      // Combined Fragments behind messages
      frag(260, 232, 575, 96, "opt", "[지식 노후(stale) · 미확인 · 실제 동작 질의 시 원본 대조 필수]", "amber"),
      frag(490, 412, 570, 92, "alt", "[재사용 가치 있는 새 사실 발견]", "purple"),
      `<line x1="490" y1="464" x2="1060" y2="464" stroke="#94a3b8" stroke-width="1.1" stroke-dasharray="5 4"/>`,
      `<text x="502" y="482" class="dg-sub" fill="#334155" font-weight="600">[else · 단발성 질의]</text>`,
      `<text x="640" y="495" class="dg-sub" fill="#64748b">정본/후보 수정 없이 세션 종료</text>`,

      // Activation Bars
      act(100, 82, 400, "slate"),
      act(315, 86, 396, "slate"),
      act(545, 166, 214, "blue"),
      act(775, 268, 314, "amber"),
      act(1000, 344, 456, "blue"),
      act(545, 434, 456, "slate"),

      // Messages
      callMsg(90, 100, 315, "1: analyze(feature_or_query, branch)", "slate"),
      // Self-call arrow on Pre-Router
      `<path d="M321,114 L365,114 L365,140 L321,140" fill="none" stroke="#64748b" stroke-width="1.5" marker-end="url(#arr-slate)"/>`,
      `<rect x="370" y="114" width="148" height="24" rx="5" fill="#ffffff" stroke="#cbd5e1"/><text x="444" y="130" text-anchor="middle" class="dg-sub" fill="#334155">2: L1→L2 Skill 활성화</text>`,

      callMsg(172, 315, 545, "3: kb_search(layer='wiki') & get_item()", "teal"),
      retMsg(210, 545, 315, "4: verified 지식 + 열람(opened) 기록", "blue"),

      callMsg(274, 315, 775, "5: p4_describe(cl) / code_search() [RO]", "amber"),
      retMsg(310, 775, 315, "6: 실제 코드 라인 · CL diff · 로그", "amber"),

      callMsg(350, 315, 1000, "7: verify_citations(opened ∧ verified ∧ 최신)", "green"),
      retMsg(392, 1000, 100, "8: [Fact]/[Conflict]/[Hypothesis] + 출처", "green"),

      callMsg(446, 1000, 545, "9: propose_candidate() → candidates/ 격리", "purple"),
    ].join(""));
  }

  // 10. UML 2.5 State Machine Diagram (Initial ●, Choice ◇, [guard], State compartments, Final ◉)
  function lifecycle() {
    const stateBox = (x, y, w, h, name, actions, tone = "blue") => {
      const c = PALETTE[tone];
      return `<g>
        <rect x="${x}" y="${y}" width="${w}" height="${h}" rx="14" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.6"/>
        <line x1="${x}" y1="${y + 26}" x2="${x + w}" y2="${y + 26}" stroke="${c.stroke}" stroke-opacity="0.45" stroke-width="1"/>
        <text x="${x + w / 2}" y="${y + 18}" text-anchor="middle" class="dg-title" fill="${c.text}">${esc(name)}</text>
        ${actions.map((a, i) => `<text x="${x + 12}" y="${y + 42 + i * 14}" class="dg-sub">${esc(a)}</text>`).join("")}
      </g>`;
    };

    const choice = (cx, cy, r = 18) =>
      `<polygon points="${cx},${cy - r} ${cx + r},${cy} ${cx},${cy + r} ${cx - r},${cy}" fill="#fffbeb" stroke="#d97706" stroke-width="1.7"/>`;

    return wrap(1120, 372, "UML 2.5 상태 머신 다이어그램 — Knowledge 검증 생명주기", [
      // Initial pseudostate ●
      `<circle cx="48" cy="126" r="9" fill="#0f172a"/>`,
      `<text x="48" y="152" text-anchor="middle" class="dg-sub">초안 생성</text>`,

      // States
      stateBox(108, 86, 214, 78, "unverified_candidate", [
        "entry / candidates/ 폴더 격리",
        "do / 신뢰 검색 기본 제외",
        "exit / SHA-256 다이제스트 계산"
      ], "amber"),

      // Choice pseudostate ◇ (5-Gate Promotion)
      choice(436, 126, 20),
      `<text x="436" y="96" text-anchor="middle" class="dg-badge" fill="#b45309">승격 게이트 (5중 검증)</text>`,
      `<text x="436" y="79" text-anchor="middle" class="dg-sub">human · digest · 1차SoT · 원천대조 · Validator</text>`,

      stateBox(588, 86, 214, 78, "verified", [
        "entry / 정본 카테고리 커밋",
        "do / Q&A · MCP 신뢰 검색 노출",
        "do / 변경 감시 대상 등록"
      ], "green"),

      stateBox(866, 86, 144, 78, "deprecated", [
        "entry / 대체 링크 명시",
        "do / 경고 배지 표시"
      ], "slate"),

      // Final state ◉ (archived)
      `<circle cx="1074" cy="126" r="13" fill="#ffffff" stroke="#0f172a" stroke-width="2"/>`,
      `<circle cx="1074" cy="126" r="7.5" fill="#0f172a"/>`,
      `<text x="1074" y="155" text-anchor="middle" class="dg-sub">archived</text>`,

      // Bottom states: rejected, stale, needs-review
      stateBox(108, 260, 214, 72, "반려 (정본 미반영)", [
        "entry / 반려 사유 로그 기록",
        "do / 정본 무변경 유지"
      ], "slate"),

      stateBox(446, 260, 214, 72, "stale", [
        "entry / 재검증 대기열 등록",
        "do / 응답 시 노후 주의 경고"
      ], "amber"),

      stateBox(724, 260, 214, 72, "needs-review", [
        "entry / 양측 출처 충돌 병기",
        "do / HITL 충돌 해결 대기"
      ], "amber"),

      // Transitions with [guard]
      arrow("M57,126 L108,126", { tone: "slate" }),
      arrow("M322,126 L416,126", { tone: "purple", label: "리뷰 요청", lx: 369, ly: 117 }),
      arrow("M456,126 L588,126", { tone: "green", label: "[5중 검증 통과]", lx: 522, ly: 117 }),
      arrow("M436,146 L436,220 L215,220 L215,260", { tone: "amber", dashed: true, label: "[검증 실패 / 2차 출처만]", lx: 325, ly: 213 }),

      arrow("M650,164 L553,260", { tone: "amber", label: "[원본 rev / P4 CL 변경]", lx: 562, ly: 204 }),
      arrow("M740,164 L831,260", { tone: "amber", label: "[설계-코드 상충]", lx: 822, ly: 204 }),

      // Revalidation back to verified
      arrow("M660,296 L695,296 L695,164", { tone: "green", dashed: true, label: "[재검증 승인]", lx: 695, ly: 235 }),
      arrow("M724,296 L695,296", { tone: "green", dashed: true }),

      // Deprecate -> Archived
      arrow("M802,126 L866,126", { tone: "slate", label: "[기능 종료]", lx: 834, ly: 117 }),
      arrow("M1010,126 L1061,126", { tone: "slate", label: "[보관]", lx: 1036, ly: 117 }),
    ].join(""));
  }

  // 15. NEW — UML 2.5 Use Case Diagram
  function umlUseCase() {
    const stickActor = (x, y, label, sub = "") => `<g>
      <circle cx="${x}" cy="${y}" r="11" fill="#ffffff" stroke="#334155" stroke-width="1.6"/>
      <line x1="${x}" y1="${y + 11}" x2="${x}" y2="${y + 37}" stroke="#334155" stroke-width="1.6"/>
      <line x1="${x - 14}" y1="${y + 20}" x2="${x + 14}" y2="${y + 20}" stroke="#334155" stroke-width="1.6"/>
      <line x1="${x}" y1="${y + 37}" x2="${x - 12}" y2="${y + 54}" stroke="#334155" stroke-width="1.6"/>
      <line x1="${x}" y1="${y + 37}" x2="${x + 12}" y2="${y + 54}" stroke="#334155" stroke-width="1.6"/>
      <text x="${x}" y="${y + 70}" text-anchor="middle" class="dg-title" style="font-size:11.5px">${esc(label)}</text>
      ${sub ? `<text x="${x}" y="${y + 84}" text-anchor="middle" class="dg-sub">${esc(sub)}</text>` : ""}
    </g>`;

    const useCase = (cx, cy, rx, ry, title, sub = "", tone = "blue") => {
      const c = PALETTE[tone] || NEUTRAL;
      return `<g>
        <ellipse cx="${cx}" cy="${cy}" rx="${rx}" ry="${ry}" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.5"/>
        <text x="${cx}" y="${sub ? cy - 2 : cy + 4}" text-anchor="middle" class="dg-title" style="font-size:11.5px;fill:${c.text}">${esc(title)}</text>
        ${sub ? `<text x="${cx}" y="${cy + 13}" text-anchor="middle" class="dg-sub">${esc(sub)}</text>` : ""}
      </g>`;
    };

    const assoc = (x1, y1, x2, y2) =>
      `<line x1="${x1}" y1="${y1}" x2="${x2}" y2="${y2}" stroke="#64748b" stroke-width="1.4"/>`;

    const stereo = (x1, y1, x2, y2, label, tone = "slate") => {
      const c = PALETTE[tone] || NEUTRAL;
      const strokeCol = c.arrow === "slate" ? "#64748b" : c.stroke;
      const mx = (x1 + x2) / 2, my = (y1 + y2) / 2;
      return `<g>
        <path d="M${x1},${y1} L${x2},${y2}" fill="none" stroke="${strokeCol}" stroke-width="1.4" stroke-dasharray="5 4" marker-end="url(#open-${c.arrow})"/>
        <text x="${mx}" y="${my - 5}" text-anchor="middle" class="dg-elbl" fill="${c.text}">${esc(label)}</text>
      </g>`;
    };

    return wrap(1120, 478, "UML 2.5 유스케이스 다이어그램", [
      // Left Human Actors
      stickActor(72, 46, "개발자", "Feature · 코드 분석"),
      stickActor(72, 162, "신규 입사자", "문서 · 온보딩 검색"),
      stickActor(72, 278, "지식 리뷰어", "승격 · 충돌 해결"),
      stickActor(72, 386, "플랫폼 운영자", "동기화 · 평가"),

      // System Boundary Rectangle
      `<rect x="176" y="16" width="728" height="446" rx="12" fill="#fcfdff" stroke="#3b82f6" stroke-width="1.8"/>`,
      `<text x="194" y="40" class="dg-zone-lbl" fill="#1d4ed8">«system» Knowledge Agent</text>`,

      // Primary Use Cases (Left column — plain Korean, generous oval space)
      useCase(344, 86, 138, 30, "UC-1 · 기능 · 코드 분석", "설계서와 실제 코드 비교", "blue"),
      useCase(344, 164, 138, 30, "UC-2 · 사내 지식 검색", "검증 요약 + 첨부 위치 찾기", "blue"),
      useCase(344, 242, 138, 30, "UC-3 · 초안 검토 · 승인", "변경 비교 후 정식 반영", "blue"),
      useCase(344, 322, 138, 30, "UC-4 · 문서 자동 수집", "Confluence + Office 추출", "slate"),
      useCase(344, 404, 138, 30, "UC-5 · 답변 품질 평가", "대표 질문으로 개선 수치 측정", "slate"),

      // Included / Extended Use Cases (Right column — plain Korean)
      useCase(722, 98, 144, 30, "원본 대조 · 출처 확인", "코드·문서 근거 직접 검증", "amber"),
      useCase(722, 200, 144, 30, "승인 검증 · Git 저장", "리뷰어 확인 후 정식 커밋", "amber"),
      useCase(722, 304, 144, 30, "민감정보 가리기 · 격리", "개인정보 마스킹 · 대기함 저장", "amber"),
      useCase(722, 404, 144, 30, "변경 감지 · 재확인 표시", "코드·문서 수정 시 자동 알림", "amber"),

      // Right External System Actors
      box(936, 56, 166, 62, "«system» Perforce", ["코드 · CL · 리비전 (RO)"], { tone: "slate" }),
      box(936, 162, 166, 62, "«system» Git 정본", ["Wiki 저장소 · 이력"], { tone: "slate" }),
      box(936, 270, 166, 62, "«system» Confluence", ["사내 문서 · Office 첨부"], { tone: "slate" }),
      box(936, 374, 166, 62, "«system» LLM API", ["클라우드 / 사내 vLLM"], { tone: "slate" }),

      // Actor -> Use Case associations
      assoc(92, 68, 210, 86),
      assoc(92, 76, 210, 160),
      assoc(92, 184, 210, 166),
      assoc(92, 300, 210, 244),
      assoc(92, 404, 210, 326),
      assoc(92, 412, 210, 404),

      // <<include>> / <<extend>> relationships
      stereo(478, 86, 588, 96, "«include»", "blue"),
      stereo(478, 160, 588, 108, "«extend»", "blue"),
      stereo(478, 242, 588, 204, "«include»", "green"),
      stereo(478, 322, 588, 306, "«include»", "amber"),
      stereo(478, 332, 588, 396, "«extend»", "amber"),
      stereo(478, 404, 588, 114, "«include»", "purple"),

      // Secondary External System associations
      assoc(864, 94, 936, 86),
      assoc(864, 200, 936, 192),
      assoc(864, 304, 936, 300),
      assoc(864, 404, 936, 404),
    ].join(""));
  }

  // 16. NEW — UML 2.5 Conceptual Domain Model (Class Diagram)
  function umlDomainModel() {
    const cls = (x, y, w, stereo, name, attrs, ops, tone = "blue") => {
      const c = PALETTE[tone];
      const h1 = stereo ? 42 : 28;
      const h2 = attrs.length * 16 + 12;
      const h3 = ops.length ? ops.length * 16 + 12 : 0;
      const totalH = h1 + h2 + h3;
      return `<g>
        <rect x="${x}" y="${y}" width="${w}" height="${totalH}" rx="7" fill="#ffffff" stroke="${c.stroke}" stroke-width="1.5"/>
        <path d="M${x},${y + 7} Q${x},${y} ${x + 7},${y} L${x + w - 7},${y} Q${x + w},${y} ${x + w},${y + 7} L${x + w},${y + h1} L${x},${y + h1} Z" fill="${c.fill}"/>
        <line x1="${x}" y1="${y + h1}" x2="${x + w}" y2="${y + h1}" stroke="${c.stroke}" stroke-width="1"/>
        ${stereo ? `<text x="${x + w / 2}" y="${y + 15}" text-anchor="middle" class="dg-badge" fill="${c.text}">${esc(stereo)}</text>` : ""}
        <text x="${x + w / 2}" y="${y + (stereo ? 33 : 19)}" text-anchor="middle" class="dg-title" fill="${c.text}">${esc(name)}</text>
        ${attrs.map((a, i) => `<text x="${x + 10}" y="${y + h1 + 16 + i * 16}" class="dg-sub" style="font-family:var(--mono);font-size:10px">${esc(a)}</text>`).join("")}
        ${ops.length ? `<line x1="${x}" y1="${y + h1 + h2}" x2="${x + w}" y2="${y + h1 + h2}" stroke="${c.stroke}" stroke-opacity="0.5" stroke-width="1"/>` : ""}
        ${ops.map((o, i) => `<text x="${x + 10}" y="${y + h1 + h2 + 16 + i * 16}" class="dg-sub" style="font-family:var(--mono);font-size:10px;fill:#0f172a">${esc(o)}</text>`).join("")}
      </g>`;
    };

    return wrap(1120, 412, "UML 2.5 개념 도메인 모델 (클래스 다이어그램)", [
      cls(24, 24, 248, "«entity»", "RawDocument (원천 문서)", [
        "+ key : String (source:id)",
        "+ title : String",
        "+ version : int?",
        "+ content_hash : SHA256",
        "+ content_format : Enum"
      ], ["+ isChanged(state) : bool"], "amber"),

      cls(24, 244, 248, "«entity»", "Attachment (Office 첨부)", [
        "+ attachment_id : String",
        "+ filename : String",
        "+ sha256 : SHA256 (실제 바이트)",
        "+ status : ParseStatus",
        "+ locator : String (p.N/시트)"
      ], ["+ parseIsolated(limits)"], "amber"),

      cls(386, 24, 278, "«aggregate root»", "KnowledgeItem (정규화 지식)", [
        "+ key : String",
        "+ layer : source | wiki | att",
        "+ body_markdown : String",
        "+ enrichment : Enrichment?",
        "+ extras : Map<String, Any>"
      ], ["+ fromRaw(doc) : KnowledgeItem"], "blue"),

      cls(386, 250, 278, "«value object»", "Chunk (검색·인용 단위)", [
        "+ chunk_id : String",
        "+ ordinal : int",
        "+ heading_path : List<String>",
        "+ text : String",
        "+ vector : Float32[dim]?"
      ], [], "teal"),

      cls(776, 24, 318, "«aggregate root»", "WikiPage (정본 위키 · v2)", [
        "+ knowledge_id : String",
        "+ category : WikiCategory",
        "+ feature_ids : List<String>",
        "+ verification_status : Enum",
        "+ verified_by : human:<id>?"
      ], ["+ promote(human, digest)", "+ markStale(trigger)"], "green"),

      cls(776, 248, 318, "«value object»", "SourceEvidence (1차 원본 근거)", [
        "+ kind : design|p4-code|p4-cl|att",
        "+ key / url / locator : String",
        "+ p4_cl : int? / revision : int?",
        "+ branch / target_version : String"
      ], ["+ isPrimarySource() : bool"], "purple"),

      // Relationships with UML Composition ◆, Aggregation ◇, Multiplicity
      // RawDocument ◆── Attachment (1 .. 0..*)
      `<path d="M148,176 L148,244" fill="none" stroke="#2563eb" stroke-width="1.6" marker-start="url(#comp-blue)"/>`,
      `<text x="162" y="192" class="dg-sub">1</text><text x="162" y="236" class="dg-sub">0..*</text><text x="192" y="214" class="dg-sub">contains</text>`,

      // RawDocument ──▶ KnowledgeItem (1 .. 1)
      arrow("M272,96 L386,96", { tone: "blue", label: "정규화·PII (1 → 1)", lx: 329, ly: 86 }),

      // KnowledgeItem ◆── Chunk (1 .. 1..*)
      `<path d="M525,176 L525,250" fill="none" stroke="#2563eb" stroke-width="1.6" marker-start="url(#comp-blue)"/>`,
      `<text x="538" y="192" class="dg-sub">1</text><text x="538" y="242" class="dg-sub">1..*</text><text x="574" y="216" class="dg-sub">split into</text>`,

      // KnowledgeItem ◇── WikiPage (1..* .. 0..*)
      `<path d="M664,96 L776,96" fill="none" stroke="#0d9488" stroke-width="1.6" marker-start="url(#aggr-teal)"/>`,
      `<text x="678" y="88" class="dg-sub">1..*</text><text x="752" y="88" class="dg-sub">0..*</text><text x="720" y="112" text-anchor="middle" class="dg-sub">컴파일</text>`,

      // WikiPage ◆── SourceEvidence (1 .. 1..*)
      `<path d="M935,192 L935,248" fill="none" stroke="#2563eb" stroke-width="1.6" marker-start="url(#comp-blue)"/>`,
      `<text x="948" y="208" class="dg-sub">1</text><text x="948" y="240" class="dg-sub">1..* (필수)</text><text x="996" y="224" class="dg-sub">cites</text>`,
    ].join(""));
  }

  // 17. NEW — UML 2.5 Deployment Diagram (3D Nodes + Artifacts + Protocol Stereotypes)
  function umlDeployment() {
    const node3d = (x, y, w, h, stereo, title, tone = "blue", dashed = false) => {
      const c = PALETTE[tone];
      const d = 12;
      return `<g>
        <polygon points="${x},${y} ${x + d},${y - d} ${x + w + d},${y - d} ${x + w},${y}" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.3" ${dashed ? 'stroke-dasharray="5 4"' : ""}/>
        <polygon points="${x + w},${y} ${x + w + d},${y - d} ${x + w + d},${y + h - d} ${x + w},${y + h}" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.3" ${dashed ? 'stroke-dasharray="5 4"' : ""}/>
        <rect x="${x}" y="${y}" width="${w}" height="${h}" fill="${c.zoneFill}" stroke="${c.stroke}" stroke-width="1.5" ${dashed ? 'stroke-dasharray="5 4"' : ""}/>
        <text x="${x + 12}" y="${y + 18}" class="dg-badge" fill="${c.text}">${esc(stereo)}</text>
        <text x="${x + 12}" y="${y + 35}" class="dg-title">${esc(title)}</text>
      </g>`;
    };

    return wrap(1120, 412, "UML 2.5 배포 다이어그램 — 사내 On-Prem 물리 노드 및 프로토콜", [
      // Left: Developer PC
      node3d(18, 42, 224, 152, "«device»", "사내 개발자 워크스테이션", "purple"),
      box(32, 88, 196, 42, "«artifact» OpenCode / CLI", ["로컬 Harness + .agents/skills/"], { tone: "purple" }),
      box(32, 140, 196, 42, "«artifact» 웹 브라우저", ["지식 검색 · HITL 리뷰 승인"], { tone: "purple" }),

      // Center: On-Prem Server Node
      node3d(296, 30, 444, 356, "«device» Linux / macOS", "사내 운영 서버 (Knowledge Agent Host)", "blue"),
      box(314, 78, 196, 62, "«executionEnv» ka web", ["FastAPI :8787 (HTTPS TLS)", "BasicAuth + Origin/CSRF"], { tone: "blue" }),
      box(526, 78, 196, 62, "«executionEnv» ka mcp", ["HTTP :8788 (+Bearer) / stdio", "ReadOnlyStore (mode=ro)"], { tone: "teal" }),
      box(314, 154, 196, 62, "«executionEnv» Cron · Sync", ["run_sync.sh · .sync.flock", "OS Sandbox (bwrap/socat)"], { tone: "amber" }),
      box(526, 154, 196, 62, "«executionEnv» Parser Worker", ["격리 서브프로세스 (Office)", "CPU 30s · RAM 2GiB 상한"], { tone: "amber" }),
      zone(314, 232, 408, 138, "«storage» 로컬 영속 볼륨 (data/)", { tone: "green" }),
      box(328, 262, 184, 44, "«artifact» knowledge.db", ["SQLite FTS5 + Vectors"], { tone: "green" }),
      box(524, 262, 184, 44, "«artifact» state.db", ["증분 상태 · wiki_outbox"], { tone: "blue" }),
      box(328, 314, 380, 44, "«artifact» Knowledge Git Repo (SSOT)", ["표준 Markdown · candidates/ · repo.lock"], { tone: "green" }),

      // Right Top: Cloud LLM Node
      node3d(804, 30, 290, 108, "«cloud service» (선택)", "클라우드 LLM API", "purple"),
      box(820, 76, 258, 48, "«API» Claude / OpenAI / Voyage", ["심층 추론 · 구조화 · Batch API · 임베딩"], { tone: "purple" }),

      // Right Mid: Internal GPU Server Node
      node3d(804, 162, 290, 108, "«device» GPU Server (선택)", "사내 추론 서버 (DGX Spark 등)", "teal"),
      box(820, 208, 258, 48, "«executionEnv» vLLM :8000/v1", ["로컬 모델(Qwen4 64K) + 로컬 임베딩"], { tone: "teal" }),

      // Right Bottom: Internal Systems Node
      node3d(804, 294, 290, 92, "«internal systems»", "사내 협업·형상 시스템", "blue"),
      box(820, 336, 258, 40, "Confluence · Perforce · Git 원격", ["수집 · 읽기 전용 p4 · Wiki 원격"], { tone: "blue" }),

      // Communication Paths with Protocol Stereotypes
      arrow("M242,108 L296,108", { tone: "purple", label: "«HTTPS»", lx: 269, ly: 98 }),
      arrow("M242,158 L296,158", { tone: "teal", label: "«MCP/Bearer»", lx: 269, ly: 148 }),
      arrow("M740,94 L804,94", { tone: "purple", label: "«HTTPS/PII후»", lx: 772, ly: 83 }),
      arrow("M740,218 L804,218", { tone: "teal", label: "«OpenAI 호환»", lx: 772, ly: 207 }),
      arrow("M740,342 L804,342", { tone: "blue", label: "«RO p4/Skill»", lx: 772, ly: 331 }),
    ].join(""));
  }

  // 11. 3-Layer Security & Cost Governance (Practical, Non-Airgap)
  function securityDeploy() {
    return wrap(1120, 324, "3중 보안 · 실행 격리 및 비용 통제 경계", [
      zone(16, 16, 336, 290, "1차 방어선 · 접근 통제 (Inbound)", { tone: "purple" }),
      box(34, 52, 300, 108, "통합 웹 콘솔 보안", [
        "• 운영자 인증(BasicAuth) 필수",
        "• 모든 변경 요청 CSRF/Origin 검증",
        "• Host 헤더 화이트리스트 제한",
        "• 외부 바인딩 시 HTTPS TLS 필수"
      ], { tone: "purple" }),
      box(34, 176, 300, 112, "MCP 서버 읽기 전용 격리", [
        "• 원격 바인딩 시 Bearer 토큰 필수",
        "• DB 읽기 전용(mode=ro) 오픈",
        "• Perforce 읽기 명령만 허용 (쓰기 차단)",
        "• 코드·로그 워크스페이스 경계 제한"
      ], { tone: "teal" }),

      zone(376, 16, 356, 290, "2차 방어선 · 실행·데이터 격리 (Inside)", { tone: "amber" }),
      box(394, 52, 320, 72, "PII · 시크릿 마스킹 필수 (Fail-Closed)", [
        "LLM 호출 전 개인정보·토큰·키 마스킹 필수",
        "수집 스크립트 최소 환경변수 + 오류 마스킹"
      ], { tone: "amber" }),
      box(394, 136, 320, 72, "Office 첨부 격리 워커", [
        "별도 서브프로세스로 파싱 격리",
        "ZIP bomb · CPU 30초 · 메모리 2GB 상한"
      ], { tone: "amber" }),
      box(394, 220, 320, 68, "동시성 잠금 & 원자적 커밋", [
        "동기화 프로세스 잠금 + Git 저장소 잠금",
        "경로 한정 커밋 · 중단 시 증분 커서 보호"
      ], { tone: "green" }),

      zone(756, 16, 348, 290, "3차 방어선 · LLM · 비용 · 오염 통제", { tone: "blue" }),
      box(774, 52, 312, 108, "LLM 비용 · 동시성 가드레일", [
        "• 세션당 예산 상한(max_budget_usd) 강제",
        "• 증분 해시 스킵으로 미변경 문서 LLM 0회",
        "• 동시 요청 Semaphore + 타임아웃 상한",
        "• 대량 초기 적재 시 Batch API(50% 절감)"
      ], { tone: "blue" }),
      box(774, 176, 312, 112, "Knowledge 오염 방지 & 샌드박스", [
        "• AI 산출물은 항상 candidates/ 격리",
        "• 1차 원본 근거 + 인간 리뷰 승인 후 정본 반영",
        "• 수집 에이전트 OS 샌드박스(inbox/ 쓰기 한정)",
        "• 거버넌스·Skill 파일 런타임 수정 금지"
      ], { tone: "teal" }),

      arrow("M352,160 L376,160", { tone: "purple" }),
      arrow("M732,160 L756,160", { tone: "amber" }),
    ].join(""));
  }

  // 12. DGX Spark 64K Context Budget
  function contextBudget() {
    const totalW = 1040, barX = 40, barY = 74, barH = 42;
    const segs = [
      { label: "정책+L1", pct: 0.05, fill: "#f1f5f9", stroke: "#94a3b8", text: "#334155" },
      { label: "L2 Skill (~4.5K)", pct: 0.11, fill: "#dbeafe", stroke: "#60a5fa", text: "#1d4ed8" },
      { label: "L3 Knowledge + 원본 코드/CL 슬라이스 (~26K)", pct: 0.37, fill: "#eff6ff", stroke: "#3b82f6", text: "#1d4ed8" },
      { label: "출력 예약 (~8K)", pct: 0.125, fill: "#ffffff", stroke: "#94a3b8", text: "#334155" },
      { label: "안전 여유 버퍼 (~24K · 동시 사용자 KV-Cache & 품질 보호)", pct: 0.345, fill: "#f8fafc", stroke: "#cbd5e1", text: "#64748b" },
    ];
    let curX = barX;
    const bars = segs.map((s) => {
      const w = totalW * s.pct;
      const g = `<g>
        <rect x="${curX}" y="${barY}" width="${w - 3}" height="${barH}" rx="6" fill="${s.fill}" stroke="${s.stroke}" stroke-width="1.3"/>
        ${w > 60 ? `<text x="${curX + (w - 3) / 2}" y="${barY + 25}" text-anchor="middle" class="dg-title" style="font-size:11px;fill:${s.text}">${esc(s.label)}</text>` : ""}
      </g>`;
      curX += w;
      return g;
    }).join("");
    const capX = barX + totalW * 0.62;
    return wrap(1120, 224, "DGX Spark 64K 컨텍스트 예산 배분도", [
      `<text x="40" y="32" class="dg-title" style="font-size:14.5px">사내 로컬 LLM (DGX Spark · Qwen4) — 기본 64K 컨텍스트 예산 설계</text>`,
      `<text x="40" y="52" class="dg-sub">모든 문서를 프롬프트에 넣지 않고 3단계(L1→L2→L3)로 필요한 조각만 로딩해 입력을 62%(~40K) 이하로 유지합니다</text>`,
      bars,
      `<line x1="${capX}" y1="${barY - 12}" x2="${capX}" y2="${barY + barH + 14}" stroke="#ea580c" stroke-width="2" stroke-dasharray="5 3"/>`,
      `<text x="${capX}" y="${barY - 16}" text-anchor="middle" class="dg-badge" fill="#c2410c">입력 소프트 상한 62% (~40K)</text>`,

      box(40, 144, 248, 64, "L1 탐색 (~1.5K)", ["공통 정책 + 전체 Skill 요약 목록", "Skill당 150 토큰 이하 유지"], { tone: "purple" }),
      box(304, 144, 248, 64, "L2 절차 활성화 (~4.5K)", ["이번 요청에 맞는 Skill 1~2개만", "본문 500줄 이하로 간결 유지"], { tone: "teal" }),
      box(568, 144, 248, 64, "L3 필요 근거 로딩 (~26K)", ["관련 위키 top-K + 코드/CL 일부", "대용량 로그는 요약 스크립트 사용"], { tone: "blue" }),
      box(832, 144, 248, 64, "운영 동시성 기준", ["기본 동시 요청 4개 · 타임아웃 120초", "심층 분석 시 128K 확장 가능"], { tone: "green" }),
    ].join(""));
  }

  // 13. 5~6 Person Team Mission Map (No code filenames — pure missions & interfaces!)
  function teamTracks() {
    return wrap(1120, 386, "5~6명 팀 미션 트랙 분업도", [
      zone(16, 14, 1088, 90, "1주차 공통 기반 · 코어 계약 동결 (T1 리드 + 1명) & 나머지 팀원은 사내 환경 기술 스파이크", { tone: "purple", dashed: false }),
      box(34, 44, 1052, 46, "T1. 코어 아키텍처 · 보안 · 통합 리드 (1명)", ["미션: 도메인 모델 & 7개 포트 인터페이스 정의 · 접근 통제/잠금/Outbox 설계 · 트랙 간 통합 및 보안 리뷰 게이트 운영"], { tone: "purple", badge: "LEAD" }),

      zone(16, 122, 1088, 248, "2~4주차 독립 병렬 트랙 — 각자 한 영역의 설계와 품질을 책임집니다", { tone: "blue" }),
      box(34, 156, 200, 194, "T2. 수집 & 첨부 파싱", [
        "담당: 1명",
        "───────────",
        "• 사내 Confluence 연동",
        "• Office 첨부 격리 파서",
        "  (PPTX · DOCX · XLSX)",
        "• HTML → Markdown 정제",
        "• PII 민감정보 마스킹",
        "• 증분/누락 재요청 설계",
        "• 야간 무인 Cron 스크립트"
      ], { tone: "amber", badge: "TRACK 2" }),

      box(248, 156, 200, 194, "T3. 지식화 & Git 위키", [
        "담당: 1명",
        "───────────",
        "• 사내 vLLM(Qwen4) 연동",
        "• 문서 구조화 프롬프트",
        "• 기존 위키 참조 컴파일러",
        "• Knowledge Schema v2",
        "• 후보 격리 & 5중 승격",
        "• 변경 시 자동 stale 설계",
        "• 위키 품질 린트 규칙"
      ], { tone: "green", badge: "TRACK 3" }),

      box(462, 156, 200, 194, "T4. 검색 · MCP · 원본 툴", [
        "담당: 1명",
        "───────────",
        "• 이중 계층 검색 DB",
        "• 키워드+벡터 하이브리드",
        "• Git → DB 무중단 재구축",
        "• Perforce 읽기 전용 툴",
        "• 코드·로그 안전 조회 툴",
        "• 원격 에이전트용 MCP",
        "  (Bearer 인증 · RO 격리)"
      ], { tone: "teal", badge: "TRACK 4" }),

      box(676, 156, 200, 194, "T5. 웹 콘솔 & 운영", [
        "담당: 1명",
        "───────────",
        "• 무빌드 통합 웹 콘솔",
        "• 위키 뷰어 & 직접 편집",
        "• 지식 관계 그래프 시각화",
        "• HITL 승격/재검증 화면",
        "• 실시간 관제 & 알림",
        "• 실행 리포트 · 비용 추적",
        "• 인증 · CSRF · TLS 적용"
      ], { tone: "blue", badge: "TRACK 5" }),

      box(890, 156, 196, 194, "T6. Skill & 정량 평가", [
        "담당: 1명 (5명이면 분담)",
        "───────────",
        "• 공통 정책(AGENTS.md)",
        "• 핵심 4종 업무 Skill 설계",
        "• 로컬 LLM Pre-Router",
        "• Golden 질문셋 구축",
        "  (15건 → 50건 확장)",
        "• 5-구성(C0~C4) 비교 평가",
        "• 3-Tier 채점 & 회귀 관리"
      ], { tone: "purple", badge: "TRACK 6" }),

      arrow("M134,90 L134,156", { tone: "amber" }),
      arrow("M348,90 L348,156", { tone: "green" }),
      arrow("M562,90 L562,156", { tone: "teal" }),
      arrow("M776,90 L776,156", { tone: "blue" }),
      arrow("M988,90 L988,156", { tone: "purple" }),
    ].join(""));
  }

  // 14. 6-Week Team Kickoff Roadmap
  function teamRoadmap() {
    const weeks = ["1주차 · 요구/계약", "2주차 · 뼈대/핵심", "3주차 · 기능 구현", "4주차 · 통합/리뷰", "5주차 · 사내 실연동", "6주차 · 평가/오픈"];
    const x0 = 180, colW = 152;
    const cols = weeks.map((w, i) => `
      <rect x="${x0 + i * colW}" y="18" width="${colW - 6}" height="28" rx="7" fill="#eff6ff" stroke="#bfdbfe"/>
      <text x="${x0 + i * colW + (colW - 6) / 2}" y="36" text-anchor="middle" class="dg-title" style="font-size:11.5px;fill:#1d4ed8">${esc(w)}</text>
      <line x1="${x0 + i * colW}" y1="52" x2="${x0 + i * colW}" y2="274" stroke="#e2e8f0" stroke-dasharray="4 4"/>
    `).join("");

    const bar = (row, startW, spanW, label, tone) => {
      const c = PALETTE[tone];
      const y = 62 + row * 34;
      const bx = x0 + startW * colW + 2;
      const bw = spanW * colW - 10;
      return `
        <rect x="${bx}" y="${y}" width="${bw}" height="24" rx="6" fill="${c.fill}" stroke="${c.stroke}" stroke-width="1.2"/>
        <text x="${bx + 9}" y="${y + 16}" class="dg-title" style="font-size:11px;fill:${c.text}">${esc(label)}</text>
      `;
    };

    const labels = [
      "T1. 코어 · 보안",
      "T2. 수집 · 파싱",
      "T3. 지식 · 위키",
      "T4. 검색 · MCP",
      "T5. 웹 · 운영",
      "T6. Skill · 평가",
    ].map((l, i) => `<text x="18" y="${78 + i * 34}" class="dg-title" style="font-size:12px">${esc(l)}</text>`).join("");

    return wrap(1120, 286, "6주 팀 실행 로드맵", [
      cols,
      labels,
      bar(0, 0, 1, "PRD·HLD·7포트 확정", "purple"),
      bar(0, 1, 3, "보안 경계 · Outbox · 잠금 · PR 게이트", "purple"),
      bar(0, 4, 2, "통합 보안 감사 · 릴리스", "green"),

      bar(1, 0, 1, "Confluence 스파이크", "amber"),
      bar(1, 1, 3, "커넥터 · 격리 파서 · PII · 누락 검증", "amber"),
      bar(1, 4, 2, "실스페이스 연동 · Cron", "green"),

      bar(2, 0, 1, "vLLM · Git 스파이크", "green"),
      bar(2, 1, 3, "vLLM 연동 · 컴파일러 · 격리/승격 · stale", "green"),
      bar(2, 4, 2, "실문서 50건 품질 튜닝", "green"),

      bar(3, 0, 1, "Perforce 권한 확인", "teal"),
      bar(3, 1, 3, "하이브리드 검색 · P4/코드/로그 · RO MCP", "teal"),
      bar(3, 4, 2, "OpenCode MCP 실연동", "green"),

      bar(4, 0, 1, "승인 UX 정책 합의", "blue"),
      bar(4, 1, 3, "웹 콘솔 · 그래프 · HITL Gate · 관제", "blue"),
      bar(4, 4, 2, "TLS 배포 · 승인 리허설", "green"),

      bar(5, 0, 1, "Golden 15건 초안", "purple"),
      bar(5, 1, 3, "핵심 4종 Skill · Pre-Router · 평가 하니스", "purple"),
      bar(5, 4, 2, "실모델 C0~C4 측정 · 오픈", "green"),
    ].join(""));
  }

  window.KICKOFF_DIAGRAMS = {
    vision,
    scope,
    umlUseCase,
    personas,
    reqToArch,
    c4Context,
    fiveLayer,
    umlDomainModel,
    hexagonal,
    syncFlow,
    qaSequence,
    lifecycle,
    umlDeployment,
    securityDeploy,
    contextBudget,
    teamTracks,
    teamRoadmap,
  };
})();
