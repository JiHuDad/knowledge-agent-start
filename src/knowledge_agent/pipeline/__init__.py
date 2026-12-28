"""Processing pipeline (T1: base.py, T2: normalize/attachments/pii, T3: enrich/chunk/link)."""

from knowledge_agent.pipeline.base import Pipeline, PipelineContext, Stage, StageSkipped

__all__ = ["Pipeline", "PipelineContext", "Stage", "StageSkipped"]
