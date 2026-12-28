"""AttachmentParser port and shared attachment models (Day-1 contract)."""

from __future__ import annotations

import hashlib
from datetime import datetime
from pathlib import Path
from typing import Any, Literal, Protocol, runtime_checkable

from pydantic import BaseModel, Field

from knowledge_agent.registry import parsers as parsers_registry

ParseStatus = Literal["parsed", "exceeded_limit", "skipped", "failed", "unsupported"]


class AttachmentParseError(ValueError):
    """Raised when an attachment cannot be parsed (corrupt, encrypted, malformed)."""


class AttachmentSecurityError(AttachmentParseError):
    """Raised when an attachment violates security bounds (ZIP bomb, path traversal, macro)."""


class AttachmentSizeLimitError(AttachmentParseError):
    """Raised when an attachment exceeds the configured file size limit."""


class MissingParserDependencyError(ImportError):
    """Raised when an optional parser library is not installed."""


class RawAttachment(BaseModel):
    """Attachment metadata and optional staged local path from a source connector."""

    attachment_id: str
    filename: str
    media_type: str = ""
    size_bytes: int | None = None
    url: str | None = None
    version: int | None = None
    updated_at: datetime | None = None
    local_path: str | None = None
    sha256: str | None = None


class ParserLimits(BaseModel):
    """Safety and size bounds applied during attachment parsing."""

    max_file_mb: float = Field(default=30.0, gt=0)
    max_zip_uncompressed_mb: float = Field(default=200.0, gt=0)
    max_zip_ratio: float = Field(default=100.0, gt=0)
    max_zip_entries: int = Field(default=5000, ge=1)
    max_slides: int = Field(default=200, ge=1)
    max_sheets: int = Field(default=30, ge=1)
    max_rows_per_sheet: int = Field(default=500, ge=1)
    max_cols_per_sheet: int = Field(default=50, ge=1)


class AttachmentSection(BaseModel):
    """A single structured slice of a parsed attachment (slide, heading section, sheet)."""

    label: str
    locator: str
    markdown: str
    metadata: dict[str, Any] = Field(default_factory=dict)


class ParsedAttachment(BaseModel):
    """Result of parsing a single attachment. Failures are isolated into status/error."""

    attachment_id: str
    filename: str
    media_type: str
    url: str | None = None
    sha256: str | None = None
    status: ParseStatus
    markdown: str = ""
    sections: list[AttachmentSection] = Field(default_factory=list)
    warnings: list[str] = Field(default_factory=list)
    error: str | None = None
    stats: dict[str, Any] = Field(default_factory=dict)


@runtime_checkable
class AttachmentParser(Protocol):
    """Port for format-specific attachment extractors."""

    name: str
    supported_extensions: tuple[str, ...]
    supported_media_types: tuple[str, ...]

    def parse(self, path: Path, *, limits: ParserLimits) -> ParsedAttachment: ...


def compute_sha256(path: Path) -> str:
    """Compute SHA-256 hex digest of a file in streaming chunks."""
    digest = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            digest.update(chunk)
    return digest.hexdigest()


__all__ = [
    "AttachmentParseError",
    "AttachmentParser",
    "AttachmentSection",
    "AttachmentSecurityError",
    "AttachmentSizeLimitError",
    "MissingParserDependencyError",
    "ParsedAttachment",
    "ParserLimits",
    "ParseStatus",
    "RawAttachment",
    "compute_sha256",
    "parsers_registry",
]
