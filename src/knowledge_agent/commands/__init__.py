"""Auto-discovered CLI subcommands.

Any track can add `commands/<name>.py` exporting:
    def register(subparsers) -> argparse.ArgumentParser: ...
    def run(args: argparse.Namespace) -> int: ...

without modifying `cli.py`.
"""
