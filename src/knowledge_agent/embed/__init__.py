"""Embedding adapters (T1: base.py, T4: hashing / openai-compat / local)."""

from knowledge_agent.embed.base import Embedder, EmbeddingError, EmbedKind, check_vectors

__all__ = ["EmbedKind", "Embedder", "EmbeddingError", "check_vectors"]
