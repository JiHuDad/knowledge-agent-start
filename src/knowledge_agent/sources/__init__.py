"""Source connectors (T1: base.py + fixtures.py, T2: Confluence / script adapters)."""

from knowledge_agent.sources.base import (
    ExpectedDocument,
    FetchRequest,
    ReportsExpected,
    SourceConnector,
    expected_of,
)

__all__ = [
    "ExpectedDocument",
    "FetchRequest",
    "ReportsExpected",
    "SourceConnector",
    "expected_of",
]
