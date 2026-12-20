# Copyright 2026 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

# Repository development targets and pinned static analysis tools.
.DEFAULT_GOAL := help
.DELETE_ON_ERROR:

GCL := custom-gcl$(if $(filter Windows_NT,$(OS)),.exe)

.PHONY: fix git-hooks help test test-race verify

# Build the linter with its plugins.
$(GCL): .custom-gcl.yml Makefile go.mod
	@version=$$(go list -m -f '{{.Version}}' github.com/golangci/golangci-lint/v2) && \
		go tool golangci-lint custom --version "$$version"

help:
	@printf '  %-14s - %s\n' \
		'make fix' 'Apply formatting and safe lint fixes' \
		'make verify' 'Run static checks' \
		'make test' 'Run Go tests with coverage and benchmark smoke checks' \
		'make test-race' 'Run Go tests with the race detector' \
		'make git-hooks' 'Install versioned Git hooks'

fix: $(GCL)
	@go mod tidy
	@# The standalone fixer can move methods across files.
	@go run github.com/maruel/methodfilecheck/cmd/methodfilecheck@$$(awk '/maruel\/methodfilecheck$$/ {getline; print $$2}' .custom-gcl.yml) -fix ./...
	@./$(GCL) run --show-stats=false --fix ./...
	@./$(GCL) fmt
	@uv run --locked ruff check --quiet --fix scripts
	@uv run --locked ruff format scripts >/dev/null
	@go tool shfmt -w $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/update_agents_file_index.py

# custom-gcl run also checks the gofmt and goimports formatters configured in
# .golangci.yml.
verify: $(GCL)
	@go tool release check
	@go mod tidy -diff
	@go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
	@./$(GCL) config verify
	@./$(GCL) run --show-stats=false ./...
	@go tool addlicense -ignore '.venv/**' -ignore '.ruff_cache/**' -ignore 'third_party/**' -ignore 'vendor/**' -check .
	@uv run --locked ruff check --quiet scripts
	@uv run --locked ruff format --check --quiet scripts
	@go tool shfmt -d $$(git ls-files '*.sh' 'scripts/hooks/*')
	@python3 scripts/lint_binaries.py
	@python3 scripts/update_agents_file_index.py --check

test:
	@go test -covermode=count -coverprofile coverage.txt -bench=. -benchtime=1x ./...

test-race:
	@go test -race -bench=. -benchtime=1x ./...

git-hooks:
	@./scripts/install-git-hooks.sh
