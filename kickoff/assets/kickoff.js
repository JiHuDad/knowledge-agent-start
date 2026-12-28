/* Clean Light-Mode Team Kickoff Briefing (PRD + HLD + Team Role Discovery).
 * Forward-looking only: encourages each of the 5~6 teammates to think through
 * requirements, architecture boundaries, and what they want to design & own. */
(() => {
  "use strict";
  const KD = window.KICKOFF_DIAGRAMS || {};
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => Array.from(el.querySelectorAll(s));
  const esc = (s) =>
    String(s ?? "")
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;");
  const root = $("#kickoff-root");

  const STORE_KEY = "knowledge_agent_kickoff_worksheet_v1";
  const loadState = () => {
    try { return JSON.parse(localStorage.getItem(STORE_KEY) || '{"picks":[],"notes":{},"qnotes":{}}'); }
    catch { return { picks: [], notes: {}, qnotes: {} }; }
  };
  const saveState = (s) => {
    try { localStorage.setItem(STORE_KEY, JSON.stringify(s)); }
    catch { /* ignore quota errors */ }
  };
  let state = loadState();
  state.picks = state.picks || [];
  state.notes = state.notes || {};
  state.qnotes = state.qnotes || {};

  let toastTimer = null;
  function showToast(msg) {
    const t = $("#toast");
    if (!t) return;
    t.textContent = msg;
    t.classList.add("show");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => t.classList.remove("show"), 2400);
  }

  let figSeq = 0;
  const figMap = new Map();
  function fig(badge, title, caption, renderFn) {
    const id = `fig-${++figSeq}`;
    figMap.set(id, { title, renderFn });
    return `<div class="card diag-card">
      <div class="diag-head">
        <h4><span class="badge">${esc(badge)}</span> ${esc(title)}</h4>
        <div style="display:flex;gap:8px;align-items:center">
          <span class="faint">${esc(caption)}</span>
          <button class="btn zoom-btn" data-zoom="${id}" title="전체 화면 확대 보기">⛶ 확대</button>
        </div>
      </div>
      <div class="diag-wrap" data-zoom="${id}">${renderFn()}</div>
    </div>`;
  }

  const CHAPTERS = [
    { id: "ch-vision", num: "01", label: "왜 시작하는가 · 범위" },
    { id: "ch-personas", num: "02", label: "사용자 · 핵심 시나리오" },
    { id: "ch-reqs", num: "03", label: "기능·비기능 요구사항" },
    { id: "ch-arch", num: "04", label: "시스템 경계 · 5-Layer" },
    { id: "ch-hex", num: "05", label: "병렬 개발 구조 (포트)" },
    { id: "ch-flows", num: "06", label: "데이터 · 요청 · 상태 흐름" },
    { id: "ch-security", num: "07", label: "배포 · 보안 · 64K 예산" },
    { id: "ch-tracks", num: "08", label: "5~6명 역할 탐색 (할 일)" },
    { id: "ch-roadmap", num: "09", label: "6주 실행 로드맵" },
    { id: "ch-decisions", num: "10", label: "함께 결정할 안건" },
  ];

  const stories = [
    [
      "① 개발자 민수",
      "\"설계서엔 5회인데 코드는 3회네? 뭐가 맞지?\"",
      "기능 이름만 물으면 설계서·실제 코드·Perforce 변경 이력을 한 번에 대조해 차이점과 근거 링크를 바로 알려줍니다.",
    ],
    [
      "② 신규 입사자 지영",
      "\"배포 문서가 7개나 되는데 어떤 게 최신이지?\"",
      "팀이 검증한 최신 요약본이 먼저 나오고, 첨부 PPT의 몇 번째 슬라이드인지 바로 열어볼 수 있습니다.",
    ],
    [
      "③ 테크 리드 현우",
      "\"AI가 틀린 내용을 정식 위키에 바로 올리면 어떡해?\"",
      "AI 초안은 검토 대기함에만 쌓입니다. 리드가 원본과 변경 내역을 보고 승인해야 팀 정식 지식으로 올라갑니다.",
    ],
    [
      "④ 운영 담당자 수진",
      "\"문서와 코드가 매일 바뀌는데 어떻게 다 챙기지?\"",
      "밤마다 바뀐 문서만 자동 수집하고, 코드가 바뀌면 관련 위키에 '다시 확인 필요' 표시를 자동으로 띄워줍니다.",
    ],
  ];

  const nfrs = [
    ["성능 · 컨텍스트 예산", "64K 기준 입력 62%(~40K) 상한", "모든 문서를 프롬프트에 넣지 않고 3단계 점진 로딩(L1→L2→L3)으로 제어, 동시 요청 수 제한"],
    ["내결함성 · 일관성", "문서 단위 격리 · 크래시 복구", "한 문서 실패가 전체 동기화를 멈추지 않으며, 중단/실패 시 증분 커서를 보호하고 재시도 가능"],
    ["자원 격리 상한", "첨부 30MB · CPU 30초 · RAM 2GB", "악성/거대 Office 파일로부터 메인 프로세스를 보호하기 위해 별도 격리 프로세스로 파싱"],
    ["보안 · 최소 권한", "PII 마스킹 필수 · 읽기 전용 기본", "LLM 호출 전 개인정보·시크릿 마스킹 필수, 웹 인증/CSRF/TLS, MCP·Perforce 읽기 전용 격리"],
  ];

  const tracks = [
    {
      id: "T1",
      badge: "purple",
      title: "T1. 코어 아키텍처 · 보안 · 통합 리드",
      mission: "팀 전체가 충돌 없이 병렬 개발할 수 있도록 도메인 모델·7개 포트 계약을 정의하고, 전역 보안 경계와 통합 품질을 책임집니다.",
      challenges: [
        "외부 SDK/DB 의존성이 0인 도메인 모델과 7개 포트 인터페이스 설계",
        "접근 통제 · PII 정책 · 동기화 잠금 · 2단계 Outbox 복구 설계",
        "트랙 간 PR 교차 리뷰 기준과 공통 설정 스키마 관리",
      ],
      think: "우리 팀이 1주차에 절대 타협하지 않고 고정해야 할 도메인 필드와 보안 불변식은 무엇일까?",
    },
    {
      id: "T2",
      badge: "amber",
      title: "T2. 원천 수집 · Office 첨부 파싱 · PII",
      mission: "사내 Confluence 문서와 첨부파일(PPTX·DOCX·XLSX)을 빠짐없이, 민감정보 유출 없이 안전하게 파이프라인에 공급합니다.",
      challenges: [
        "사내 Confluence 수집 방식(스크립트 우선) 및 누락 문서 감지·재요청",
        "Office 첨부파일의 ZIP bomb·메모리 폭주 방어용 별도 프로세스 파싱",
        "LLM 호출 전 반드시 통과하는 PII·시크릿 마스킹 규칙 및 야간 Cron 운영",
      ],
      think: "사내 Confluence에서 가장 까다로운 문서/첨부 형식과 반드시 마스킹해야 할 사내 민감정보 패턴은 무엇일까?",
    },
    {
      id: "T3",
      badge: "green",
      title: "T3. 로컬 LLM · Git 위키 컴파일 · Lifecycle",
      mission: "문서를 단순 요약 나열이 아니라, 기존 지식을 참조해 병합·충돌 표시·노후 감지까지 관리되는 살아있는 Git 위키로 만듭니다.",
      challenges: [
        "DGX Spark vLLM(Qwen4 64K) 구조화 출력(guided_json) 및 실패 보정",
        "기존 위키 top-K를 보고 생성/병합/충돌을 판단하는 컴파일러 & 검증기",
        "후보 격리(candidates/) → 5중 인간 승격 → 원본·P4 CL 변경 시 자동 stale",
      ],
      think: "AI가 만든 위키 초안이 정본을 오염시키지 않으려면 어떤 자동 검증 규칙과 승인 단계가 가장 실용적일까?",
    },
    {
      id: "T4",
      badge: "teal",
      title: "T4. 하이브리드 검색 · MCP · 원본(P4/코드) 툴",
      mission: "위키와 원천/첨부를 빠르게 검색하고, 에이전트가 실제 Perforce 코드·CL·로그를 읽기 전용으로 안전하게 대조하게 합니다.",
      challenges: [
        "SQLite FTS5(한국어 조사 대응) + 벡터 하이브리드(RRF) & 무중단 재인덱싱",
        "Perforce 읽기 전용 래퍼(쓰기/인젝션 차단) 및 코드·로그 슬라이스 조회",
        "OpenCode 등 외부 에이전트가 IP 기반으로 연결할 읽기 전용 MCP 서버(+Bearer)",
      ],
      think: "개발자가 실제 코드와 CL을 조회할 때 에이전트에게 어떤 도구를 주면 가장 정확하고 안전할까?",
    },
    {
      id: "T5",
      badge: "blue",
      title: "T5. 통합 웹 콘솔 · HITL 승인 · 운영 관제",
      mission: "비개발자·리뷰어·운영자 누구나 지식을 탐색하고, Diff를 보고 승격 승인하며, 동기화 현황과 비용을 한눈에 보게 합니다.",
      challenges: [
        "외부 CDN/빌드 도구 없이 사내망에서 바로 뜨는 통합 웹 콘솔 UX",
        "위키 뷰어·직접 편집·지식 관계 그래프·HITL 승격/충돌 해결 화면",
        "운영자 인증·CSRF·TLS 보안 적용 및 실행 이력·실패 알림·비용 리포트",
      ],
      think: "지식 리뷰어가 1분 안에 초안의 신뢰성을 판단하고 승인/반려하려면 화면에 어떤 정보가 꼭 보여야 할까?",
    },
    {
      id: "T6",
      badge: "purple",
      title: "T6. Agent Skills · Pre-Router · 정량 평가",
      mission: "업무별 분석 절차를 표준 Skill로 정리하고, 에이전트가 진짜 똑똑해졌는지 5-구성 비교 평가로 증명합니다. (5명 팀이면 전원 분담)",
      challenges: [
        "공통 거버넌스 정책 + 핵심 4종 업무 Skill(Feature·코드·수집·검증) 작성",
        "로컬 LLM의 Skill 선택 정확도를 높이는 규칙 기반 Pre-Router 설계",
        "Golden 질문셋(15→50건) 구축 및 Base ~ Full Agent 5-구성 11대 지표 측정",
      ],
      think: "우리 시스템이 '성공했다'고 말할 수 있는 사내 대표 질문 15개와 합격 기준은 무엇일까?",
    },
  ];

  const decisionTopics = [
    ["안건 1 · Knowledge와 Skill의 분리", "사실 정보는 Git 위키로, 분석 절차는 표준 Skill 패키지로 분리한다.", "단일 RAG 챗봇 대비 유지보수·컨텍스트 효율이 높지만, 초기 스키마 합의가 필요하다."],
    ["안건 2 · 기존 Harness(OpenCode/Claude) 표준 재사용", "자체 Skill 엔진을 새로 만들지 않고 표준 .agents/skills/ 규격을 따르며 얇은 Pre-Router만 보완한다.", "개발 부담을 줄이고 도구 교체 유연성을 확보한다."],
    ["안건 3 · 초안 격리(candidates/) & 1차 원본 근거 강제", "AI 산출물은 정본을 직접 덮어쓰지 않고 격리 후 인간 승인을 거친다.", "승인 단계가 추가되지만 Knowledge 오염을 구조적으로 차단한다."],
    ["안건 4 · 멀티 LLM 지원 (클라우드 API + 사내 GPU vLLM 병행)", "포트 구조로 클라우드 LLM(Claude/OpenAI)과 사내 vLLM(Qwen4 등)을 용도·비용에 따라 선택·비교할 수 있게 설계한다.", "로컬 모델과 상용 모델 간 구조화 출력/도구 호출 품질 차이를 평가 하니스로 정량 비교한다."],
    ["안건 5 · 5-구성 비교 평가(Base / +K / +S / +K+S / Full)", "감이 아니라 정량 지표(정확도·인용·환각·토큰·지연)로 각 계층의 기여도를 검증한다.", "1주차부터 Golden 질문 15건 초안을 함께 모아야 한다."],
  ];

  const openQuestions = [
    "[Q1] 사내 Confluence 수집 방식(export 스크립트 유무, 첨부 다운로드 지원, 허용 도메인)은?",
    "[Q2] 사내 Perforce CLI 인증 방식, 대상 Depot/Branch 규격, 읽기 전용 서비스 계정 정책은?",
    "[Q3] 사용할 주력 LLM 조합(클라우드 Claude/OpenAI API vs 사내 GPU vLLM, 임베딩 모델, 월 예산 상한)은?",
    "[Q4] 사내 OpenCode 배포 표준 및 MCP 서버(stdio vs 원격 IP HTTP) 연결 방식은?",
    "[Q5] 지식 정본 Git 저장소 위치와 후보 → 정본 승인 주체(웹 콘솔 vs Git PR)는?",
    "[Q6] 1주차에 만들 대표 질문(Golden Dataset 15~20건)은 누가 어떤 영역에서 낼 것인가?",
    "[Q7] 장애 로그·패킷 캡처 접근 경로와 반드시 마스킹해야 할 사내 민감정보 기준은?",
  ];

  root.innerHTML = `
    <section class="hero">
      <div class="eyebrow">TEAM KICKOFF · 요구사항 (PRD) + 상위 설계 (HLD)</div>
      <h1>Knowledge Agent 프로젝트 킥오프</h1>
      <p class="lead">
        5~6명의 팀원이 함께 시작하기 위한 <b>요구사항과 상위 아키텍처 청사진</b>입니다.
        표준 S/W 설계 다이어그램(<b>UML 2.5 Use Case · Class · Sequence · State · Deployment · C4</b>)을 포함한 <b>17개 다이어그램</b>으로 전체 구조를 이해하고, 각자 어떤 영역을 주도적으로 설계·구현할지 고민해 보세요.
        <span class="faint">(모든 그림은 클릭하면 크게 볼 수 있습니다.)</span>
      </p>
      <div class="hero-meta">
        <span class="pill">👥 권장 팀 규모: 5~6명</span>
        <span class="pill">📅 목표 기간: 6주 (1주차 계약 동결 → 2~4주차 병렬 구현)</span>
        <span class="pill">🔒 핵심 원칙: Hybrid LLM · PII 보호 · Read-First · HITL 승인</span>
      </div>
      <div class="color-legend" aria-label="다이어그램 색상 범례">
        <span class="legend-title">다이어그램 색상 규칙 (3색 통일)</span>
        <span class="lg-item"><i class="sw sw-neutral"></i><b>흰색/회색</b> 일반 구성요소 · 액터 · 외부 시스템</span>
        <span class="lg-item"><i class="sw sw-blue"></i><b>파란색</b> 핵심 시스템 · 주요 흐름 · 정본(verified)</span>
        <span class="lg-item"><i class="sw sw-amber"></i><b>주황색</b> 보안 · PII · 검증 게이트 · 주의/제약</span>
      </div>
    </section>

    <div class="layout">
      <nav class="toc" id="toc">
        <div class="toc-title">목차 · 10 Chapters</div>
        ${CHAPTERS.map((c) => `<a href="#${c.id}" data-id="${c.id}"><span class="toc-num">${c.num}</span><span>${esc(c.label)}</span></a>`).join("")}
      </nav>

      <div class="chapters">
        <!-- 01 -->
        <section class="chapter" id="ch-vision">
          <div class="ch-head"><span class="ch-num">01</span><div><h2>왜 이 프로젝트를 시작하는가? (비전 · 목표 · 범위)</h2><p>우리가 해결하려는 핵심 문제와, 팀이 집중할 범위(In-Scope) vs 의도적으로 제외할 범위(Non-Goals)</p></div></div>
          <div class="diag-stack">
            ${fig("AS-IS / TO-BE", "문제점 vs 목표 시스템 전환도", "단순 문서 검색을 넘어 근거 기반 기술 문제 해결 에이전트로 전환", KD.vision)}
            ${fig("Scope Boundary", "프로젝트 범위 경계도 (In-Scope vs Non-Goals)", "무엇에 집중하고 무엇을 의도적으로 하지 않을지 킥오프에서 합의", KD.scope)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 우리 조직에서 가장 시간이 많이 드는 지식 탐색·분석 업무는 무엇이며, Non-Goals 중 예외가 필요한 항목이 있는가?</div>
        </section>

        <!-- 02 -->
        <section class="chapter" id="ch-personas">
          <div class="ch-head"><span class="ch-num">02</span><div><h2>누구를 위해 만드는가? (실제 사용 스토리 & 유스케이스)</h2><p>전문 용어 없이, 우리 팀 4명의 하루에서 어떤 불편이 어떻게 해결되는지 먼저 살펴봅니다</p></div></div>
          <div class="grid g2" style="margin-bottom:16px">
            ${stories.map(([who, pain, after]) => `<div class="card"><span class="badge">${esc(who)}</span><h4 style="margin:8px 0 6px">${esc(pain)}</h4><div class="muted" style="font-size:13.5px">→ ${esc(after)}</div></div>`).join("")}
          </div>
          <div class="diag-stack">
            ${fig("Story Flow", "4대 사용자별 일상 흐름 (상황 → 행동 → 시스템 → 결과)", "누가 어떤 상황에서 무엇을 얻는지 한눈에 보는 4단계 흐름", KD.personas)}
            ${fig("UML Use Case", "UML 유스케이스 다이어그램 (기능 경계 · «include» · «extend»)", "위 4명의 스토리를 소프트웨어 기능 경계와 공통 검증으로 정리", KD.umlUseCase)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 위 4명 중 우리 팀에서 가장 시급하게 해결해야 할 1순위 스토리는 누구의 문제인가?</div>
        </section>

        <!-- 03 -->
        <section class="chapter" id="ch-reqs">
          <div class="ch-head"><span class="ch-num">03</span><div><h2>무엇을 만들어야 하는가? (기능 · 비기능 요구사항)</h2><p>4대 기능 요구사항 기둥이 어떤 아키텍처 영역과 완료 기준(Acceptance Criteria)으로 이어지는지 정리</p></div></div>
          ${fig("RTM Traceability", "기능 요구사항(FR) → 목표 아키텍처 → 완료 기준(AC) 매핑", "요구사항에서 검증 기준까지 누락 없이 연결하는 설계 기준선", KD.reqToArch)}
          <div class="grid g2" style="margin-top:14px">
            ${nfrs.map(([t, kpi, d]) => `<div class="card"><span class="badge teal">NFR</span><div class="faint" style="margin-top:6px;font-weight:600">${esc(t)}</div><h4 style="margin:2px 0 6px;color:var(--blue)">${esc(kpi)}</h4><div class="muted" style="font-size:13.5px">${esc(d)}</div></div>`).join("")}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 사내 실환경 기준으로 NFR 수치(동시성 4, 첨부 30MB, 64K 컨텍스트 예산)를 조정해야 할 부분이 있는가?</div>
        </section>

        <!-- 04 -->
        <section class="chapter" id="ch-arch">
          <div class="ch-head"><span class="ch-num">04</span><div><h2>전체 큰 그림 — 시스템 경계 & 5-Layer 아키텍처</h2><p>외부 사내 시스템과의 경계(C4 L1/L2)와 시스템 내부 5개 논리 계층의 책임 구분</p></div></div>
          <div class="diag-stack">
            ${fig("C4 L1 / L2", "시스템 컨텍스트 & 런타임 경계도", "사용자 · 프로세스(CLI/Web/MCP/격리 파서) · 저장소 · 외부 신뢰 경계", KD.c4Context)}
            ${fig("Layered Arch", "5-Layer 논리 아키텍처 블루프린트", "Governance · Skill · Knowledge · Source of Truth · Tool/Interface 역할 분리", KD.fiveLayer)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 사내에 추가로 연동해야 할 원천 시스템(예: Jira, GitLab, 이슈 트래커)이 1차 범위에 포함되어야 하는가, 2차 확장으로 둘 것인가?</div>
        </section>

        <!-- 05 -->
        <section class="chapter" id="ch-hex">
          <div class="ch-head"><span class="ch-num">05</span><div><h2>5~6명이 충돌 없이 나눠 만드는 법 (개념 도메인 모델 & 헥사고날 포트)</h2><p>1주차에 공유 도메인 모델(UML Class)과 7개 포트 계약을 합의하면, 2주차부터 각 팀원이 독립적으로 개발할 수 있습니다</p></div></div>
          <div class="diag-stack">
            ${fig("UML Class", "개념 도메인 모델 (엔티티 · 합성 ◆ · 집합 ◇ · 다중성)", "전 트랙이 공유하는 6대 핵심 도메인 개념과 1차 원본 근거(1..*) 제약", KD.umlDomainModel)}
            ${fig("Component / DIP", "헥사고날 아키텍처 (Ports & Adapters)", "순수 도메인 코어 + 7개 인터페이스 계약을 중심으로 좌우 어댑터를 독립 분담", KD.hexagonal)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 1주차에 도메인 모델과 7개 포트 인터페이스를 확정할 때, 트랙 간 데이터 주고받기에서 빠지면 안 되는 필드는 무엇일까?</div>
        </section>

        <!-- 06 -->
        <section class="chapter" id="ch-flows">
          <div class="ch-head"><span class="ch-num">06</span><div><h2>데이터와 요청은 어떻게 흐르는가? (DFD · UML 시퀀스 · UML 상태 머신)</h2><p>① 수집·마스킹·승격 파이프라인 ② UML 2.5 시퀀스(활성 바 · opt/alt 분기) ③ UML 2.5 상태 머신(● · ◇ · [guard] · ◉)</p></div></div>
          <div class="diag-stack">
            ${fig("DFD / Pipeline", "흐름 1 · 지식 수집 → PII 마스킹 → 초안 격리 → 인간 승인", "문서 단위 실패 격리 + 크래시 복구 Outbox + 정본 승격 게이트", KD.syncFlow)}
            ${fig("UML Sequence", "흐름 2 · 기술 문제 분석 & 인용 검증 시퀀스 (opt · alt 프레임)", "활성 바(Execution) · 동기 호출/점선 반환 · opt(원본 대조) · alt(지식 환류)", KD.qaSequence)}
            ${fig("UML State Machine", "흐름 3 · Knowledge 오염 방지 상태 머신 (● · ◇ · [guard] · ◉)", "초기 상태(●) → 후보 격리 → 5중 승격 분기(◇) → verified ↔ stale/needs-review → archived(◉)", KD.lifecycle)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 모든 위키 초안을 인간이 승인하는 구조에서 리뷰 병목을 줄이려면 어떤 UI/알림 또는 저위험 예외 정책이 필요할까?</div>
        </section>

        <!-- 07 -->
        <section class="chapter" id="ch-security">
          <div class="ch-head"><span class="ch-num">07</span><div><h2>배포 토폴로지 · 3중 보안/비용 경계 · 64K 컨텍스트 예산</h2><p>UML 2.5 배포 다이어그램으로 서버·클라우드/사내 LLM·협업 시스템 연결을 정의하고, 실무 보안·비용 가드레일을 고정합니다</p></div></div>
          <div class="diag-stack">
            ${fig("UML Deployment", "배포 다이어그램 (물리 노드 · 아티팩트 · 통신 프로토콜)", "개발자 PC ↔ 운영 서버(:8787/:8788) ↔ 클라우드 LLM · 사내 GPU(선택) · Confluence/Perforce/Git", KD.umlDeployment)}
            ${fig("Security Boundary", "3중 보안 · 실행 격리 및 비용 통제 경계", "접근 인증/RO 격리 · PII/파서 격리/잠금 · LLM 예산 상한 & 오염 방지", KD.securityDeploy)}
            ${fig("NFR Budget", "컨텍스트 토큰 예산 설계 (64K 로컬 모델 기준 예시)", "Progressive Disclosure(L1→L2→L3)로 입력을 62%(~40K) 이하로 제어해 비용과 추론 품질을 동시 최적화", KD.contextBudget)}
          </div>
          <div class="discuss"><b>💬 팀 토론 포인트</b> 사내 보안 심사 관점에서 추가로 충족해야 할 인증 방식(SSO/사내 인증서/감사 로그)이 있는가?</div>
        </section>

        <!-- 08 -->
        <section class="chapter" id="ch-tracks">
          <div class="ch-head"><span class="ch-num">08</span><div><h2>5~6명 팀 역할 탐색 — "나는 어떤 영역을 설계·리드할까?"</h2><p>관심 있는 트랙을 선택하고, 내가 맡는다면 어떻게 설계할지·어떤 점이 궁금한지 아래에 메모해 보세요 (브라우저 자동 저장)</p></div></div>
          ${fig("Team Ownership", "5~6명 팀 미션 트랙 분업 맵 (T1 ~ T6)", "포트 경계 기반 6개 독립 트랙 · 5명 팀이면 T6는 T1과 전원이 분담", KD.teamTracks)}
          <div class="grid g2" style="margin-top:16px">
            ${tracks.map((tr) => {
              const picked = state.picks.includes(tr.id);
              const note = state.notes[tr.id] || "";
              return `<div class="card track-card ${picked ? "picked" : ""}" data-track="${tr.id}">
                <div class="track-top">
                  <div>
                    <span class="badge ${tr.badge}">${tr.id}</span>
                    <h4 style="margin-top:6px">${esc(tr.title)}</h4>
                  </div>
                  <button class="btn pick-btn" data-pick="${tr.id}">${picked ? "✓ 관심 선택됨" : "🙋 관심 트랙"}</button>
                </div>
                <div class="muted" style="font-size:13.5px">${esc(tr.mission)}</div>
                <div>
                  <div class="faint" style="font-weight:700;margin-bottom:4px">핵심 설계 과제</div>
                  <ul>${tr.challenges.map((c) => `<li>${esc(c)}</li>`).join("")}</ul>
                </div>
                <div class="think-box"><b>🤔 스스로 생각해 볼 질문</b>${esc(tr.think)}</div>
                <textarea class="note-box" data-tnote="${tr.id}" placeholder="내가 이 트랙을 맡는다면 어떤 아이디어나 질문이 있나요?">${esc(note)}</textarea>
              </div>`;
            }).join("")}
          </div>
        </section>

        <!-- 09 -->
        <section class="chapter" id="ch-roadmap">
          <div class="ch-head"><span class="ch-num">09</span><div><h2>6주 실행 로드맵 (1주차가 가장 중요합니다)</h2><p>Day 1부터 각자 코딩하지 않고, 1주차에 요구사항·포트 계약·사내 스파이크를 끝낸 뒤 2주차부터 병렬 가속합니다</p></div></div>
          ${fig("6-Week Gantt", "6주 팀 병렬 실행 타임라인", "W1 요구/계약/스파이크 → W2~W4 병렬 설계·구현 → W5 사내 실연동 → W6 정량 평가·오픈", KD.teamRoadmap)}
          <div class="grid g3" style="margin-top:14px">
            <div class="card"><span class="badge purple">1주차 · 전원</span><h4 style="margin-top:8px">요구사항 & Golden 15건</h4><div class="muted" style="font-size:13.5px">핵심 시나리오와 보안 원칙을 합의하고, 팀원당 3개씩 사내 대표 질문(Golden Dataset 초안)을 작성합니다.</div></div>
            <div class="card"><span class="badge teal">1주차 · 코어 1~2명</span><h4 style="margin-top:8px">7개 포트 & E2E 뼈대</h4><div class="muted" style="font-size:13.5px">도메인 모델, 7개 인터페이스 계약, 오프라인 샘플(fixtures)로 도는 최소 뼈대를 먼저 공유합니다.</div></div>
            <div class="card"><span class="badge amber">1주차 · 나머지 3~4명</span><h4 style="margin-top:8px">사내 연동 기술 스파이크</h4><div class="muted" style="font-size:13.5px">Confluence 수집 형식, Perforce 읽기 권한, DGX Spark 64K vLLM, Git 원격 승인 방식을 사전에 확인합니다.</div></div>
          </div>
        </section>

        <!-- 10 -->
        <section class="chapter" id="ch-decisions">
          <div class="ch-head"><span class="ch-num">10</span><div><h2>킥오프 미팅에서 함께 결정할 사항</h2><p>우리 팀이 설계에 착수하기 전에 합의해야 할 핵심 아키텍처 안건 5가지와 1주차 확인 질문 7가지</p></div></div>

          <div class="card">
            <h4>⚖ 함께 합의할 핵심 아키텍처 안건 (5건)</h4>
            <div class="table-wrap"><table><thead><tr><th>안건</th><th>제안 방향</th><th>고려할 Trade-off</th></tr></thead><tbody>
              ${decisionTopics.map(([a, b, c]) => `<tr><td><b>${esc(a)}</b></td><td>${esc(b)}</td><td class="muted">${esc(c)}</td></tr>`).join("")}
            </tbody></table></div>
          </div>

          <div class="card" style="margin-top:16px">
            <div style="display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap">
              <h4>❓ 1주차에 확인·확정할 질문 (Open Questions)</h4>
              <button class="btn" id="btnCopyBottom">📋 내 트랙·질문 메모 Markdown 복사</button>
            </div>
            <div class="dec-list">
              ${openQuestions.map((q, i) => `
                <div class="dec-item">
                  <div style="margin-bottom:6px"><b>${esc(q)}</b></div>
                  <textarea class="note-box" data-qnote="Q${i + 1}" placeholder="담당자 / 확인된 내용 / 팀 합의 사항을 메모하세요…">${esc(state.qnotes[`Q${i + 1}`] || "")}</textarea>
                </div>
              `).join("")}
            </div>
          </div>
        </section>
      </div>
    </div>
  `;

  // Track selection & memo persistence
  $$("[data-pick]", root).forEach((btn) => btn.addEventListener("click", () => {
    const id = btn.dataset.pick;
    const card = $(`.track-card[data-track="${id}"]`, root);
    const has = state.picks.includes(id);
    state.picks = has ? state.picks.filter((x) => x !== id) : [...state.picks, id];
    saveState(state);
    card.classList.toggle("picked", !has);
    btn.textContent = !has ? "✓ 관심 선택됨" : "🙋 관심 트랙";
  }));

  $$("[data-tnote]", root).forEach((ta) => ta.addEventListener("input", () => {
    state.notes[ta.dataset.tnote] = ta.value;
    saveState(state);
  }));

  $$("[data-qnote]", root).forEach((ta) => ta.addEventListener("input", () => {
    state.qnotes[ta.dataset.qnote] = ta.value;
    saveState(state);
  }));

  // Export kickoff notes as Markdown
  function exportNotesMarkdown() {
    const lines = [
      "# Knowledge Agent — 킥오프 개인/팀 메모",
      "",
      `- 관심 트랙: ${state.picks.length ? state.picks.join(", ") : "(미선택)"}`,
      "",
      "## 트랙별 아이디어 & 질문",
    ];
    for (const tr of tracks) {
      const picked = state.picks.includes(tr.id) ? " [관심]" : "";
      const note = (state.notes[tr.id] || "").trim();
      if (picked || note) {
        lines.push(`- **${tr.title}${picked}**: ${note || "(메모 없음)"}`);
      }
    }
    lines.push("", "## 1주차 Open Questions 확인 메모");
    openQuestions.forEach((q, i) => {
      const note = (state.qnotes[`Q${i + 1}`] || "").trim();
      if (note) lines.push(`- ${q}\n  - 메모: ${note}`);
    });
    return lines.join("\n");
  }

  async function copyNotes() {
    const md = exportNotesMarkdown();
    try {
      await navigator.clipboard.writeText(md);
      showToast("킥오프 메모를 Markdown으로 복사했습니다.");
    } catch {
      const ta = document.createElement("textarea");
      ta.value = md;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand("copy");
      ta.remove();
      showToast("킥오프 메모를 복사했습니다.");
    }
  }
  $("#btnCopyNotes")?.addEventListener("click", copyNotes);
  $("#btnCopyBottom", root)?.addEventListener("click", copyNotes);
  $("#btnPrint")?.addEventListener("click", () => window.print());

  // Lightbox Zoom
  const lb = $("#lightbox"), lbTitle = $("#lbTitle"), lbBody = $("#lbBody");
  function openZoom(id) {
    const entry = figMap.get(id);
    if (!entry) return;
    lbTitle.textContent = entry.title;
    lbBody.innerHTML = entry.renderFn();
    lb.classList.add("open");
    lb.setAttribute("aria-hidden", "false");
  }
  function closeZoom() {
    lb.classList.remove("open");
    lb.setAttribute("aria-hidden", "true");
    lbBody.innerHTML = "";
  }
  $$("[data-zoom]", root).forEach((el) => el.addEventListener("click", (e) => {
    e.stopPropagation();
    openZoom(el.dataset.zoom);
  }));
  $("#lbClose").addEventListener("click", closeZoom);
  lb.addEventListener("click", (e) => { if (e.target === lb) closeZoom(); });
  document.addEventListener("keydown", (e) => { if (e.key === "Escape") closeZoom(); });

  // TOC smooth scroll + scroll-spy
  $$("#toc a").forEach((a) => a.addEventListener("click", (e) => {
    e.preventDefault();
    document.getElementById(a.dataset.id)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }));
  const spy = new IntersectionObserver((entries) => {
    for (const e of entries) if (e.isIntersecting) {
      $$("#toc a").forEach((a) => a.classList.toggle("on", a.dataset.id === e.target.id));
    }
  }, { rootMargin: "-90px 0px -65% 0px" });
  $$(".chapter", root).forEach((ch) => spy.observe(ch));

  window.addEventListener("scroll", () => {
    const bar = $("#readbar");
    const h = document.documentElement;
    if (bar) bar.style.width = `${(h.scrollTop / Math.max(1, h.scrollHeight - h.clientHeight)) * 100}%`;
  }, { passive: true });
})();
