"""Domain models for the Git-backed standard LLM Wiki (Schema v2)."""

from __future__ import annotations

from datetime import datetime
from typing import Literal

from pydantic import BaseModel, Field, model_validator

from knowledge_agent.domain.models import GroundedClaim, HeldFact, utcnow

WikiCategory = Literal[
    "concepts",
    "processes",
    "entities",
    "decisions",
    "architecture",
    "features",
    "components",
    "protocols",
    "troubleshooting",
    "known-issues",
]
WikiStatus = Literal["active", "needs-review", "deprecated", "merged"]
VerificationStatus = Literal[
    "unverified_candidate",
    "verified",
    "stale",
    "needs-review",
    "deprecated",
    "archived",
]
EvidenceGrade = Literal["source-verified", "doc-only", "human-curated", "unverified"]
SourceKind = Literal[
    "design-doc",
    "feature-spec",
    "p4-code",
    "p4-cl",
    "test-result",
    "log",
    "confluence",
    "attachment",
    "wiki",
    "other",
]
WikiPatchAction = Literal["create", "update", "merge", "supersede", "conflict", "deprecate"]
LintSeverity = Literal["error", "warning", "info"]

CANDIDATES_DIR = "candidates"

WIKI_CATEGORIES: tuple[WikiCategory, ...] = (
    "concepts",
    "processes",
    "entities",
    "decisions",
    "architecture",
    "features",
    "components",
    "protocols",
    "troubleshooting",
    "known-issues",
)

VERIFICATION_STATUSES: tuple[VerificationStatus, ...] = (
    "unverified_candidate",
    "verified",
    "stale",
    "needs-review",
    "deprecated",
    "archived",
)

EVIDENCE_GRADES: tuple[EvidenceGrade, ...] = (
    "source-verified",
    "doc-only",
    "human-curated",
    "unverified",
)

SOURCE_KINDS: tuple[SourceKind, ...] = (
    "design-doc",
    "feature-spec",
    "p4-code",
    "p4-cl",
    "test-result",
    "log",
    "confluence",
    "attachment",
    "wiki",
    "other",
)


class CodeRevisionRef(BaseModel):
    """Source code file revision snapshot linking a wiki page to a VCS file/rev/CL."""

    path: str
    rev: int | None = None
    cl: int | None = None


class WikiSourceRef(BaseModel):
    """Provenance reference linking a wiki page back to a source document or attachment."""

    key: str
    title: str
    kind: SourceKind = "confluence"
    url: str | None = None
    version: int | None = None
    sha256: str | None = None
    locator: str | None = None  # e.g. "slide 3" or "Costs!A1:D20"


class WikiPage(BaseModel):
    """A canonical Markdown wiki page stored in the Knowledge Git Repo."""

    path: str  # relative POSIX path like "concepts/deploy-pipeline.md"
    title: str
    category: WikiCategory
    status: WikiStatus = "active"
    summary: str = ""
    topics: list[str] = Field(default_factory=list)
    entities: list[str] = Field(default_factory=list)
    sources: list[WikiSourceRef] = Field(default_factory=list)
    updated_at: datetime = Field(default_factory=utcnow)
    compiled_by: str = "heuristic-wiki"
    human_edited: bool = False
    body_markdown: str = ""
    # Schema v2 metadata fields
    knowledge_id: str | None = None
    feature_ids: list[str] = Field(default_factory=list)
    components: list[str] = Field(default_factory=list)
    target_version: str | None = None
    branch: str | None = None
    p4_cls: list[int] = Field(default_factory=list)
    revisions: list[CodeRevisionRef] = Field(default_factory=list)
    verification_status: VerificationStatus = "needs-review"
    evidence_grade: EvidenceGrade = "unverified"
    created_at: datetime | None = None
    last_verified_at: datetime | None = None
    verified_by: str | None = None
    related_knowledge: list[str] = Field(default_factory=list)
    # Fact-level grounding & held-fact quarantine
    claims: list[GroundedClaim] = Field(default_factory=list)
    held_facts: list[HeldFact] = Field(default_factory=list)

    @model_validator(mode="after")
    def _default_candidate_status(self) -> WikiPage:
        """Default pages under candidates/ to unverified_candidate when not explicitly set."""
        if self.path.strip().startswith(f"{CANDIDATES_DIR}/"):
            if "verification_status" not in self.model_fields_set:
                self.verification_status = "unverified_candidate"
            if "evidence_grade" not in self.model_fields_set:
                self.evidence_grade = "unverified"
        return self


class WikiPatch(BaseModel):
    """A single planned wiki edit produced by a WikiCompiler."""

    action: WikiPatchAction
    path: str
    title: str
    category: WikiCategory
    status: WikiStatus = "active"
    summary: str = ""
    topics: list[str] = Field(default_factory=list)
    entities: list[str] = Field(default_factory=list)
    sources: list[WikiSourceRef] = Field(default_factory=list)
    body_markdown: str
    reason: str = ""
    merged_into: str | None = None
    knowledge_id: str | None = None
    feature_ids: list[str] = Field(default_factory=list)
    components: list[str] = Field(default_factory=list)
    target_version: str | None = None
    branch: str | None = None
    p4_cls: list[int] = Field(default_factory=list)
    revisions: list[CodeRevisionRef] = Field(default_factory=list)
    verification_status: VerificationStatus = "needs-review"
    evidence_grade: EvidenceGrade = "unverified"
    created_at: datetime | None = None
    last_verified_at: datetime | None = None
    verified_by: str | None = None
    related_knowledge: list[str] = Field(default_factory=list)
    claims: list[GroundedClaim] = Field(default_factory=list)
    held_facts: list[HeldFact] = Field(default_factory=list)


class WikiChangePlan(BaseModel):
    """Structured output of a WikiCompiler describing planned wiki edits."""

    rationale: str = ""
    patches: list[WikiPatch] = Field(default_factory=list)


class WikiValidationIssue(BaseModel):
    """Deterministic validation failure for a wiki patch."""

    path: str
    code: str
    message: str


class WikiCompileResult(BaseModel):
    """Outcome of applying a WikiChangePlan to the Git wiki repository."""

    applied: list[str] = Field(default_factory=list)
    rejected: list[WikiValidationIssue] = Field(default_factory=list)
    conflicts: list[str] = Field(default_factory=list)
    source_cards: list[str] = Field(default_factory=list)
    held_facts: list[HeldFact] = Field(default_factory=list)
    commit_sha: str | None = None
    branch: str | None = None


class WikiLintIssue(BaseModel):
    """A single structural or consistency issue detected by wiki lint."""

    path: str
    code: str
    message: str
    severity: LintSeverity = "warning"
    related_path: str | None = None


class WikiLintReport(BaseModel):
    """Summary of wiki health checks."""

    total_pages: int = 0
    issues: list[WikiLintIssue] = Field(default_factory=list)

    @property
    def has_errors(self) -> bool:
        return any(issue.severity == "error" for issue in self.issues)

    def counts_by_code(self) -> dict[str, int]:
        counts: dict[str, int] = {}
        for issue in self.issues:
            counts[issue.code] = counts.get(issue.code, 0) + 1
        return counts
