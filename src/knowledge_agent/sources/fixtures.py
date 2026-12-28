"""Reads RawDocument JSON files from a directory. Used for offline development and tests.

Reports the directory's in-scope documents as its expected list. `withhold` simulates
an unreliable source: `{"1002": 1}` leaves document 1002 out of the first fetch so
missing-document retry logic can be tested deterministically offline.
"""

from __future__ import annotations

import json
from collections.abc import AsyncIterator
from pathlib import Path

from knowledge_agent.domain.models import RawDocument
from knowledge_agent.registry import sources
from knowledge_agent.sources.base import ExpectedDocument, FetchRequest


@sources.register("fixtures")
class FixtureConnector:
    def __init__(
        self,
        name: str,
        path: str | Path,
        withhold: dict[str, int] | None = None,
        report_expected: bool = True,
        **_: object,
    ) -> None:
        self.name = name
        self.path = Path(path)
        self.withhold = {str(k): int(v) for k, v in (withhold or {}).items()}
        self.report_expected = report_expected
        self.fetch_calls = 0
        self.last_expected: list[ExpectedDocument] | None = None

    def _load(self) -> list[RawDocument]:
        docs: list[RawDocument] = []
        for file in sorted(self.path.glob("*.json")):
            data = json.loads(file.read_text(encoding="utf-8"))
            data["source"] = self.name
            docs.append(RawDocument.model_validate(data))
        return docs

    @staticmethod
    def _in_scope(doc: RawDocument, request: FetchRequest) -> bool:
        if request.spaces and doc.space_key not in request.spaces:
            return False
        if request.labels and not set(request.labels) & set(doc.labels):
            return False
        return not set(request.exclude_labels) & set(doc.labels)

    async def fetch(self, request: FetchRequest) -> AsyncIterator[RawDocument]:
        self.fetch_calls += 1
        self.last_expected = None
        docs = [d for d in self._load() if self._in_scope(d, request)]
        wanted = set(request.ids) if request.ids is not None else None
        count = 0
        for doc in docs:
            if wanted is not None:
                if doc.external_id not in wanted:
                    continue
            elif request.since and doc.updated_at and doc.updated_at < request.since:
                continue
            if self.withhold.get(doc.external_id, 0) >= self.fetch_calls:
                continue
            yield doc
            count += 1
            if request.limit and count >= request.limit:
                break
        if self.report_expected and wanted is None:
            self.last_expected = [
                ExpectedDocument(external_id=d.external_id, version=d.version, title=d.title)
                for d in docs
            ]
