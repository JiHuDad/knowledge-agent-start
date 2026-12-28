"""Plugin registries and conflict-free built-in auto-discovery.

Adapters register themselves with a decorator on import:

    @sources.register("confluence")
    class ConfluenceConnector: ...

Adding a new adapter means adding a file in the corresponding package — no shared
registry list to edit, keeping parallel track development conflict-free.
"""

from __future__ import annotations

import logging
from collections.abc import Callable
from importlib.metadata import entry_points
from typing import Any, Generic, TypeVar

log = logging.getLogger(__name__)

T = TypeVar("T")


class UnknownPluginError(KeyError):
    pass


class Registry(Generic[T]):
    def __init__(self, kind: str) -> None:
        self.kind = kind
        self.group = f"knowledge_agent.{kind}"
        self._factories: dict[str, Callable[..., T]] = {}
        self._entry_points_loaded = False

    def register(self, name: str) -> Callable[[Callable[..., T]], Callable[..., T]]:
        def decorator(factory: Callable[..., T]) -> Callable[..., T]:
            if name in self._factories and self._factories[name] is not factory:
                raise ValueError(f"{self.kind} plugin '{name}' is already registered")
            self._factories[name] = factory
            return factory

        return decorator

    def _load_entry_points(self) -> None:
        if self._entry_points_loaded:
            return
        self._entry_points_loaded = True
        for ep in entry_points(group=self.group):
            if ep.name in self._factories:
                continue
            try:
                self._factories[ep.name] = ep.load()
            except Exception:  # a broken plugin must not take down the core
                log.exception("failed to load %s plugin '%s'", self.kind, ep.name)

    def names(self) -> list[str]:
        self._load_entry_points()
        return sorted(self._factories)

    def get(self, name: str) -> Callable[..., T]:
        self._load_entry_points()
        try:
            return self._factories[name]
        except KeyError:
            raise UnknownPluginError(
                f"unknown {self.kind} plugin '{name}'. available: {', '.join(self.names())}"
            ) from None

    def create(self, name: str, /, **kwargs: Any) -> T:
        return self.get(name)(**kwargs)


sources: Registry[Any] = Registry("sources")
parsers: Registry[Any] = Registry("parsers")
stages: Registry[Any] = Registry("stages")
enrichers: Registry[Any] = Registry("enrichers")
compilers: Registry[Any] = Registry("compilers")
stores: Registry[Any] = Registry("stores")
sinks: Registry[Any] = Registry("sinks")
embedders: Registry[Any] = Registry("embedders")
verifiers: Registry[Any] = Registry("verifiers")

ALL = {
    r.kind: r
    for r in (sources, parsers, stages, enrichers, compilers, stores, sinks, embedders, verifiers)
}

BUILTIN_PACKAGES = (
    "sources",
    "parsers",
    "pipeline",
    "wiki",
    "llm",
    "store",
    "sinks",
    "embed",
)


def builtin_modules() -> list[str]:
    import importlib
    import pkgutil

    found: list[str] = []
    for pkg in BUILTIN_PACKAGES:
        try:
            package = importlib.import_module(f"knowledge_agent.{pkg}")
        except ModuleNotFoundError:
            continue
        for info in pkgutil.iter_modules(package.__path__):
            if info.name in ("base", "models") or info.name.startswith("_"):
                continue
            found.append(f"knowledge_agent.{pkg}.{info.name}")
    return sorted(found)


def load_builtins() -> None:
    """Import built-in adapter modules so their @register decorators run."""
    import importlib

    for module in builtin_modules():
        importlib.import_module(module)
