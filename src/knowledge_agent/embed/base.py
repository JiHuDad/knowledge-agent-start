"""Embedder port: text -> fixed-size vector.

Adapters register with `@knowledge_agent.registry.embedders.register("<name>")`.
"""

from __future__ import annotations

import math
from collections.abc import Sequence
from typing import Literal, Protocol, runtime_checkable

EmbedKind = Literal["document", "query"]


class EmbeddingError(RuntimeError):
    """An embedder could not produce vectors (API failure, bad response, space mismatch)."""


@runtime_checkable
class Embedder(Protocol):
    # Identity of the vector space. Must change whenever vectors stop being comparable.
    name: str
    dim: int

    def embed(self, texts: Sequence[str], kind: EmbedKind = "document") -> list[list[float]]:
        """One vector of length `dim` per input text, in input order."""
        ...


def check_vectors(embedder: Embedder, texts: Sequence[str], vectors: list[list[float]]) -> None:
    """Validate an embedder's output shape; raise EmbeddingError instead of storing garbage."""
    if len(vectors) != len(texts):
        raise EmbeddingError(
            f"embedder '{embedder.name}' returned {len(vectors)} vectors for {len(texts)} texts"
        )
    for v in vectors:
        if len(v) != embedder.dim:
            raise EmbeddingError(
                f"embedder '{embedder.name}' returned a {len(v)}-dim vector, expected {embedder.dim}"
            )
        if not all(math.isfinite(value) for value in v):
            raise EmbeddingError(f"embedder '{embedder.name}' returned NaN or infinity")
