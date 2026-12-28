.PHONY: install test lint kickoff tracks-up tracks-status

install:
	uv sync --extra dev

test:
	uv run pytest -q

lint:
	uv run ruff check src tests

kickoff:
	open kickoff/index.html

tracks-up:
	scripts/tracks.sh up

tracks-status:
	scripts/tracks.sh status
