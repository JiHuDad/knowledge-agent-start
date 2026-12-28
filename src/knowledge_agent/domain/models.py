"""Core domain models. No I/O, no third-party service knowledge."""

from __future__ import annotations

import hashlib
from datetime import UTC, datetime
from typing import Any, Literal

from pydantic import BaseModel, Field

ContentFormat = Literal["markdown", "storage", "html", "text"]
DocType = Literal[
    "how-to", "reference", "decision", "runbook", "meeting-notes", "spec", "overview", "other"
]
EntityKind = Literal["system", "service", "team", "person", "term", "other"]
Freshness = Literal["current", "possibly-outdated", "outdated"]
RelationKind = Literal[
    "parent",
    "child",
    "links-to",
    "shares-topic",
    "wiki-link",
    "has-attachment",
    "derived-from",
]
KnowledgeLayer = Literal["source", "wiki", "attachment"]
FactStatus = Literal["current", "superseded", "retracted"]
ClaimKind = Literal["entity", "relation", "fact"]
HeldReason = Literal[
    "evidence_not_found",
    "schema_violation",
    "type_conflict",
    "low_agreement",
    "status_cue_missing",
]


def utcnow() -> datetime:
    return datetime.now(UTC)


class RawDocument(BaseModel):
    """What every source connector must produce. The acquisition contract."""

    source: str
    external_id: str
    title: str
    body: str
    content_format: ContentFormat = "markdown"
    url: str | None = None
    space_key: str | None = None
    version: int | None = None
    updated_at: datetime | None = None
    author: str | None = None
    labels: list[str] = Field(default_factory=list)
    ancestors: list[str] = Field(default_factory=list)
    metadata: dict[str, Any] = Field(default_factory=dict)
    fetched_at: datetime = Field(default_factory=utcnow)

    @property
    def key(self) -> str:
        return f"{self.source}:{self.external_id}"

    @property
    def content_hash(self) -> str:
        h = hashlib.sha256()
        h.update(self.title.encode())
        h.update(b"\x00")
        h.update(self.body.encode())
        return h.hexdigest()


class DocLocator(BaseModel):
    """Structured location inside a source document or attachment."""

    page: int | None = None
    slide: int | None = None
    sheet: str | None = None
    cell_range: str | None = None
    paragraph: int | None = None
    section: str | None = None
    file: str | None = None
    line: int | None = None
    pointer: str | None = None

    def is_empty(self) -> bool:
        return all(
            getattr(self, f) is None
            for f in (
                "page",
                "slide",
                "sheet",
                "cell_range",
                "paragraph",
                "section",
                "file",
                "line",
                "pointer",
            )
        )

    def describe(self) -> str:
        """Render a concise human-readable locator such as `spec.pdf, page 4` or `Sales!A1:D20`."""
        parts: list[str] = []
        if self.file:
            parts.append(self.file)
        if self.page is not None:
            parts.append(f"page {self.page}")
        if self.slide is not None:
            parts.append(f"slide {self.slide}")
        if self.sheet and self.cell_range:
            parts.append(f"{self.sheet}!{self.cell_range}")
        elif self.sheet:
            parts.append(f"sheet {self.sheet}")
        elif self.cell_range:
            parts.append(self.cell_range)
        if self.paragraph is not None:
            parts.append(f"paragraph {self.paragraph}")
        if self.section:
            parts.append(self.section)
        if self.line is not None:
            parts.append(f"line {self.line}")
        if self.pointer:
            parts.append(self.pointer)
        return ", ".join(parts)


class FactLineage(BaseModel):
    """Audit trail describing how a fact was produced and which gate accepted it."""

    source_sha256: str = ""
    strategy: str = ""
    models: list[str] = Field(default_factory=list)
    accepted_by: str = "unchecked"


class GroundedClaim(BaseModel):
    """A single extracted entity, relation, or factual claim anchored to a source quote."""

    claim_id: str
    kind: ClaimKind = "fact"
    subject: str
    predicate: str | None = None
    object: str | None = None
    aliases: list[str] = Field(default_factory=list)
    source_key: str | None = None
    evidence_quote: str = ""
    locator: DocLocator | None = None
    status: FactStatus = "current"
    retracted_reason: str | None = None
    verified: bool | None = None
    lineage: FactLineage = Field(default_factory=FactLineage)


class HeldFact(BaseModel):
    """A claim quarantined with a structured reason instead of being dropped or trusted."""

    claim: GroundedClaim
    reason: HeldReason
    verifier: str
    detail: dict[str, Any] = Field(default_factory=dict)


class KnownEntity(BaseModel):
    """Canonical entity record fed back from verified Knowledge for resolution."""

    canonical_id: str
    entity_type: str
    name: str
    aliases: list[str] = Field(default_factory=list)
    canonical_key: str | None = None
    status: Literal["active", "superseded", "retracted"] = "active"
    superseded_by: str | None = None

    @property
    def is_current(self) -> bool:
        return self.status == "active"


class Entity(BaseModel):
    name: str
    kind: EntityKind
    description: str
    aliases: list[str] = Field(default_factory=list)
    canonical_id: str | None = None
    evidence_quote: str | None = None


class QAPair(BaseModel):
    question: str
    answer: str


class FreshnessAssessment(BaseModel):
    status: Freshness
    reason: str


class Enrichment(BaseModel):
    """Semantic structure extracted by an Enricher (Hybrid LLM or heuristic)."""

    summary: str
    key_points: list[str]
    doc_type: DocType
    topics: list[str]
    entities: list[Entity]
    faqs: list[QAPair]
    freshness: FreshnessAssessment
    language: str


class Chunk(BaseModel):
    id: str
    item_key: str
    ordinal: int
    heading_path: list[str] = Field(default_factory=list)
    text: str


class Relation(BaseModel):
    kind: RelationKind
    target: str  # item key when resolvable, otherwise a title or URL
    label: str | None = None
    evidence_quote: str | None = None
    status: FactStatus = "current"


class KnowledgeItem(BaseModel):
    """A processed, structured unit of knowledge derived from one RawDocument."""

    key: str
    layer: KnowledgeLayer = "source"
    git_path: str | None = None
    source: str
    external_id: str
    title: str
    url: str | None = None
    space_key: str | None = None
    version: int | None = None
    updated_at: datetime | None = None
    author: str | None = None
    labels: list[str] = Field(default_factory=list)
    ancestors: list[str] = Field(default_factory=list)
    content_hash: str
    raw_format: ContentFormat
    raw_body: str
    body_markdown: str = ""
    enrichment: Enrichment | None = None
    chunks: list[Chunk] = Field(default_factory=list)
    relations: list[Relation] = Field(default_factory=list)
    notes: list[str] = Field(default_factory=list)
    # Namespaced data owned by one feature (e.g. extras["pii"], extras["attachments"]).
    # Persisted with the item; core code never interprets it.
    extras: dict[str, Any] = Field(default_factory=dict)
    processed_at: datetime | None = None

    @classmethod
    def from_raw(cls, raw: RawDocument) -> KnowledgeItem:
        return cls(
            key=raw.key,
            source=raw.source,
            external_id=raw.external_id,
            title=raw.title,
            url=raw.url,
            space_key=raw.space_key,
            version=raw.version,
            updated_at=raw.updated_at,
            author=raw.author,
            labels=list(raw.labels),
            ancestors=list(raw.ancestors),
            content_hash=raw.content_hash,
            raw_format=raw.content_format,
            raw_body=raw.body,
            body_markdown=raw.body if raw.content_format in ("markdown", "text") else "",
            extras={"source": dict(raw.metadata)} if raw.metadata else {},
        )


class SearchHit(BaseModel):
    item_key: str
    chunk_id: str
    title: str
    url: str | None
    heading_path: list[str]
    snippet: str
    score: float
    layer: KnowledgeLayer = "source"
