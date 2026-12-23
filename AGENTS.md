# panicparse

Run `make help` for available targets. Before committing, run `make fix`,
`make verify`, and `make test`. Install Git hooks with `make git-hooks`.

`make test` runs coverage and benchmark smoke checks.
Use `make test-race` for race checks.

Run scripts with `python3` and ruff with `uv run --locked`.

When a change affects users, record the outcome and any upgrade steps in
[RELEASE_NOTES.md](RELEASE_NOTES.md) in the same change.

## File index

[AGENTS_INDEX.md](AGENTS_INDEX.md) maps source files to their topics; nested
`AGENTS_INDEX.md` files cover large subdirectories. Read it to choose which files to open
before you list directories or search the repository.
