"""Sink port: publishes processed items (Git wiki, markdown files, etc.)."""

from __future__ import annotations

from typing import Protocol, runtime_checkable

from knowledge_agent.domain.models import KnowledgeItem
from knowledge_agent.store.base import KnowledgeStore


@runtime_checkable
class Sink(Protocol):
    name: str

    def write(self, item: KnowledgeItem, store: KnowledgeStore) -> None: ...
    def close(self) -> None: ...
