"""Enricher port: KnowledgeItem -> Enrichment."""

from __future__ import annotations

from typing import Protocol, runtime_checkable

from knowledge_agent.domain.models import Enrichment, KnowledgeItem


class EnrichmentSkipped(Exception):
    """The enricher declined this document (refusal, context budget exceeded). Not a fatal error."""


@runtime_checkable
class Enricher(Protocol):
    async def enrich(self, item: KnowledgeItem) -> Enrichment: ...
