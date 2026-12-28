"""SourceConnector port."""

from __future__ import annotations

from collections.abc import AsyncIterator
from datetime import datetime
from typing import Protocol, runtime_checkable

from pydantic import BaseModel, Field, field_validator

from knowledge_agent.domain.models import RawDocument


class FetchRequest(BaseModel):
    """What to collect. Every field is optional; connectors use what they understand."""

    spaces: list[str] = Field(default_factory=list)
    root_pages: list[str] = Field(default_factory=list)
    labels: list[str] = Field(default_factory=list)
    exclude_labels: list[str] = Field(default_factory=list)
    query: str | None = None
    since: datetime | None = None
    limit: int | None = None
    known_versions: dict[str, int | None] = Field(default_factory=dict)
    # Re-request mode: fetch exactly these documents (by external_id), nothing else.
    ids: list[str] | None = None


class ExpectedDocument(BaseModel):
    """One document a connector says belongs to the requested scope."""

    external_id: str
    version: int | None = None
    title: str | None = None

    @field_validator("external_id", mode="before")
    @classmethod
    def _id_to_str(cls, v: object) -> object:
        if isinstance(v, int) and not isinstance(v, bool):
            return str(v)
        if isinstance(v, str):
            v = v.strip()
            if not v:
                raise ValueError("external_id is empty")
        return v


@runtime_checkable
class SourceConnector(Protocol):
    name: str

    def fetch(self, request: FetchRequest) -> AsyncIterator[RawDocument]:
        """Yield raw documents. Implementations are async generators."""
        ...


@runtime_checkable
class ReportsExpected(Protocol):
    """Optional capability: after `fetch()` finishes, `last_expected` holds the scope's
    expected document list, or None when unavailable."""

    last_expected: list[ExpectedDocument] | None


def expected_of(connector: object) -> list[ExpectedDocument] | None:
    return getattr(connector, "last_expected", None)
