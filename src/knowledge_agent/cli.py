"""CLI entry point (`ka`) with automatic subcommand discovery under `commands/`."""

from __future__ import annotations

import argparse
import importlib
import pkgutil
import sys
from collections.abc import Sequence

from knowledge_agent import __version__, commands, registry


def _cmd_plugins(_args: argparse.Namespace) -> int:
    registry.load_builtins()
    for kind, reg in registry.ALL.items():
        names = reg.names()
        listing = ", ".join(names) if names else "(none yet)"
        print(f"{kind:10s}: {listing}")
    return 0


def _discover_commands(subparsers: argparse._SubParsersAction[argparse.ArgumentParser]) -> None:
    """Auto-discover `commands/<name>.py` modules implementing `register(sub)` and `run(args)`."""
    for info in sorted(pkgutil.iter_modules(commands.__path__), key=lambda m: m.name):
        if info.name.startswith("_"):
            continue
        mod = importlib.import_module(f"knowledge_agent.commands.{info.name}")
        register = getattr(mod, "register", None)
        run = getattr(mod, "run", None)
        if callable(register) and callable(run):
            parser = register(subparsers)
            if parser is not None and not hasattr(parser, "_ka_handler_set"):
                parser.set_defaults(_handler=run)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        prog="ka",
        description="Knowledge Agent CLI (starter skeleton)",
    )
    parser.add_argument("--version", action="version", version=f"knowledge-agent {__version__}")
    parser.add_argument(
        "-c",
        "--config",
        default="knowledge-agent.toml",
        help="Path to knowledge-agent.toml",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    plugins_p = sub.add_parser("plugins", help="List registered built-in and entry-point plugins")
    plugins_p.set_defaults(_handler=_cmd_plugins)

    _discover_commands(sub)
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    handler = getattr(args, "_handler", None)
    if handler is None:
        parser.print_help()
        return 2
    return int(handler(args))


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
