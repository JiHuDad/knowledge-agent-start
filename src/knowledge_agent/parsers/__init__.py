"""Attachment parsers (T1: base.py contract, T2: PPTX/DOCX/XLSX + OOXML sandbox)."""

from knowledge_agent.parsers.base import (
    AttachmentParseError,
    AttachmentParser,
    AttachmentSection,
    AttachmentSecurityError,
    AttachmentSizeLimitError,
    MissingParserDependencyError,
    ParsedAttachment,
    ParserLimits,
    ParseStatus,
    RawAttachment,
    compute_sha256,
    parsers_registry,
)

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
