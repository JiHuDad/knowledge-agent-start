"""Stage port and the pipeline runner."""

from __future__ import annotations

import logging
from dataclasses import dataclass, field
from typing import Any, Protocol, runtime_checkable

from knowledge_agent.domain.models import KnowledgeItem, utcnow

log = logging.getLogger(__name__)


class StageSkipped(Exception):
    """Raised by a stage that could not do its work but should not fail the document."""


@dataclass
class PipelineContext:
    """Shared, read-mostly context for stages (settings, services)."""

    services: dict[str, Any] = field(default_factory=dict)


@runtime_checkable
class Stage(Protocol):
    name: str

    async def process(self, item: KnowledgeItem, ctx: PipelineContext) -> KnowledgeItem: ...


class Pipeline:
    def __init__(self, stages: list[Stage]) -> None:
        self.stages = stages

    async def run(self, item: KnowledgeItem, ctx: PipelineContext) -> KnowledgeItem:
        for stage in self.stages:
            try:
                item = await stage.process(item, ctx)
            except StageSkipped as e:
                log.warning("%s: stage %s skipped: %s", item.key, stage.name, e)
                item.notes.append(f"{stage.name}_skipped: {e}")
        item.processed_at = utcnow()
        return item
