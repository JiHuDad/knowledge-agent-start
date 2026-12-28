"""TOML configuration loader for Hybrid LLM and track-extensible settings."""

from __future__ import annotations

import tomllib
from pathlib import Path
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field


class ProjectConfig(BaseModel):
    data_dir: Path = Path("data")


class LlmConfig(BaseModel):
    """Hybrid LLM settings: supports heuristic, cloud APIs (Claude/OpenAI), and internal vLLM."""

    model_config = ConfigDict(extra="allow")

    enricher: str = "heuristic"
    model: str = "claude-opus-5-5"
    base_url: str | None = None
    max_context_tokens: int | None = None
    input_budget_ratio: float = Field(default=0.62, gt=0.1, le=0.95)
    max_tokens: int = Field(default=16000, ge=256)
    max_concurrency: int = Field(default=4, ge=1)
    timeout_s: float = Field(default=120.0, gt=0)
    max_body_chars: int = Field(default=400_000, ge=1000)


class AgentConfig(BaseModel):
    model: str = "claude-opus-5-5"
    max_turns: int = Field(default=200, ge=1)
    max_budget_usd: float = Field(default=20.0, gt=0)


class PiiConfig(BaseModel):
    mode: Literal["mask", "redact"] = "mask"


class ChunkConfig(BaseModel):
    max_chars: int = Field(default=2000, ge=200)
    overlap: int = Field(default=200, ge=0)


class PipelineConfig(BaseModel):
    model_config = ConfigDict(extra="allow")

    stages: list[str] = Field(
        default_factory=lambda: ["normalize", "parse-attachments", "pii", "enrich", "chunk", "link"]
    )
    pii: PiiConfig = Field(default_factory=PiiConfig)
    chunk: ChunkConfig = Field(default_factory=ChunkConfig)


class Settings(BaseModel):
    """Top-level configuration parsed from `knowledge-agent.toml`."""

    project: ProjectConfig = Field(default_factory=ProjectConfig)
    llm: LlmConfig = Field(default_factory=LlmConfig)
    agent: AgentConfig = Field(default_factory=AgentConfig)
    sources: list[dict[str, Any]] = Field(default_factory=list)
    pipeline: PipelineConfig = Field(default_factory=PipelineConfig)
    store: dict[str, Any] = Field(default_factory=lambda: {"type": "sqlite"})
    sinks: list[dict[str, Any]] = Field(default_factory=list)
    # Track-owned feature settings live under [ext.<feature>] so config.py stays conflict-free.
    ext: dict[str, dict[str, Any]] = Field(default_factory=dict)

    def ext_config(self, feature: str) -> dict[str, Any]:
        """Return the `[ext.<feature>]` dictionary (empty dict if unset)."""
        return dict(self.ext.get(feature, {}))


def load_settings(path: str | Path = "knowledge-agent.toml") -> Settings:
    """Load and validate settings from a TOML file."""
    p = Path(path)
    if not p.exists():
        raise FileNotFoundError(f"config file not found: {p}")
    raw = tomllib.loads(p.read_text(encoding="utf-8"))
    return Settings.model_validate(raw)
