"""Day-1 core contract & walking-skeleton smoke tests.

Verifies that all shared contracts (domain models, Wiki Schema v2, 7 ports, registry,
config loader, fixtures connector, pipeline runner, embedder guard, CLI) work 100% offline.
"""

from __future__ import annotations

from pathlib import Path

import pytest

from knowledge_agent import cli, registry
from knowledge_agent.config import load_settings
from knowledge_agent.domain.models import DocLocator, KnowledgeItem, RawDocument
from knowledge_agent.embed.base import Embedder, EmbeddingError, EmbedKind, check_vectors
from knowledge_agent.pipeline.base import Pipeline, PipelineContext, StageSkipped
from knowledge_agent.sources.base import FetchRequest, expected_of
from knowledge_agent.wiki.models import CANDIDATES_DIR, WikiPage, WikiSourceRef

REPO_ROOT = Path(__file__).resolve().parent.parent
FIXTURES_DIR = REPO_ROOT / "tests" / "fixtures" / "confluence"
EXAMPLE_CONFIG = REPO_ROOT / "config" / "knowledge-agent.example.toml"


def test_raw_document_and_knowledge_item_contract() -> None:
    raw = RawDocument(
        source="confluence",
        external_id="1001",
        title="Deploy Guide",
        body="# Steps\nRun deploy.",
        content_format="markdown",
        labels=["ops"],
        metadata={"space": "ENG"},
    )
    assert raw.key == "confluence:1001"
    assert len(raw.content_hash) == 64

    item = KnowledgeItem.from_raw(raw)
    assert item.key == raw.key
    assert item.body_markdown == raw.body
    assert item.extras["source"] == {"space": "ENG"}

    loc = DocLocator(file="architecture.pptx", slide=4)
    assert loc.describe() == "architecture.pptx, slide 4"
    assert not loc.is_empty()


def test_wiki_page_candidate_quarantine_defaults() -> None:
    candidate = WikiPage(
        path=f"{CANDIDATES_DIR}/deploy-guide.md",
        title="Deploy Guide",
        category="processes",
        sources=[WikiSourceRef(key="confluence:1001", title="Deploy Guide", kind="confluence")],
    )
    assert candidate.verification_status == "unverified_candidate"
    assert candidate.evidence_grade == "unverified"

    regular = WikiPage(
        path="processes/deploy-guide.md",
        title="Deploy Guide",
        category="processes",
    )
    assert regular.verification_status == "needs-review"


def test_load_example_config_hybrid_llm() -> None:
    settings = load_settings(EXAMPLE_CONFIG)
    assert settings.project.data_dir == Path("data")
    assert settings.llm.enricher == "heuristic"
    assert settings.pipeline.pii.mode == "mask"
    assert settings.store["type"] == "sqlite"
    assert settings.ext_config("acquisition")["fail_on_missing"] is True
    assert settings.ext_config("eval")["k"] == 5


@pytest.mark.asyncio
async def test_registry_and_fixture_connector_streaming_and_withhold() -> None:
    registry.load_builtins()
    assert "fixtures" in registry.sources.names()

    connector = registry.sources.create(
        "fixtures",
        name="fixtures",
        path=FIXTURES_DIR,
        withhold={"1002": 1},
    )
    req = FetchRequest(exclude_labels=["draft"])
    first_pass = [doc async for doc in connector.fetch(req)]
    first_ids = {d.external_id for d in first_pass}
    expected = expected_of(connector)
    assert expected is not None
    expected_ids = {e.external_id for e in expected}

    # Draft (1003) excluded, 1002 withheld on first fetch but reported in expected list
    assert "1003" not in expected_ids
    assert "1002" in expected_ids
    assert "1002" not in first_ids

    # Re-request recovers withheld document
    missing = sorted(expected_ids - first_ids)
    recovered = [doc async for doc in connector.fetch(FetchRequest(ids=missing))]
    assert [d.external_id for d in recovered] == ["1002"]


@pytest.mark.asyncio
async def test_pipeline_isolates_stage_skipped() -> None:
    class SkipStage:
        name = "flaky-enrich"

        async def process(self, item: KnowledgeItem, ctx: PipelineContext) -> KnowledgeItem:
            raise StageSkipped("body exceeds 64k budget")

    class PassStage:
        name = "tagger"

        async def process(self, item: KnowledgeItem, ctx: PipelineContext) -> KnowledgeItem:
            item.extras["tagged"] = True
            return item

    raw = RawDocument(source="fixtures", external_id="99", title="Long Doc", body="hello")
    item = KnowledgeItem.from_raw(raw)

    pipeline = Pipeline([SkipStage(), PassStage()])
    out = await pipeline.run(item, PipelineContext())

    assert out.processed_at is not None
    assert out.extras["tagged"] is True
    assert any("flaky-enrich_skipped" in note for note in out.notes)


def test_embedder_check_vectors_guard() -> None:
    class DummyEmbedder:
        name = "dummy-v1"
        dim = 3

        def embed(self, texts: list[str], kind: EmbedKind = "document") -> list[list[float]]:
            return [[0.1, 0.2, 0.3] for _ in texts]

    emb = DummyEmbedder()
    assert isinstance(emb, Embedder)
    check_vectors(emb, ["a", "b"], [[0.1, 0.2, 0.3], [0.4, 0.5, 0.6]])

    with pytest.raises(EmbeddingError):
        check_vectors(emb, ["a"], [[0.1, 0.2]])  # wrong dim

    with pytest.raises(EmbeddingError):
        check_vectors(emb, ["a"], [[float("nan"), 0.2, 0.3]])  # NaN rejected


def test_cli_plugins_command_exits_zero(capsys: pytest.CaptureFixture[str]) -> None:
    code = cli.main(["plugins"])
    assert code == 0
    captured = capsys.readouterr()
    assert "sources" in captured.out
    assert "fixtures" in captured.out
