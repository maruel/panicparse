#!/usr/bin/env python3
# Copyright 2025 Marc-Antoine Ruel. All rights reserved.
# Use of this source code is governed under the Apache License, Version 2.0
# that can be found in the LICENSE file.

"""AGENTS_INDEX.md generation, first-line topic validation

To opt in a directory, create an AGENTS_INDEX.md whose first line is a heading
that lists the directory's topics:

    # HTTP handlers, middleware, server wiring

The script rewrites every AGENTS_INDEX.md in the current directory and its
descendants, keeping the heading. A parent index lists each nested
AGENTS_INDEX.md instead of the files below it. The root AGENTS.md must link the
root AGENTS_INDEX.md. Each .agents-index-ignore adds glob exclusions relative to
its own directory; exclusions apply to that directory and its descendants.
"""

# Canonical source: https://github.com/maruel/tagline/blob/main/update_agents_file_index.py
import argparse
import collections
import fnmatch
import os
import re
import subprocess
import sys

INDEX_FILE = "AGENTS_INDEX.md"
TOPIC_SCAN_LINES = 20
# A Go doc comment opener; the topic line must precede the doc comment.
GO_DOC_COMMENT = re.compile(r"(Package|Command) [\w-]+\b")
# Suggest a nested index when a large index has a subdirectory with many entries.
SPLIT_MAX_ENTRIES = 80
SPLIT_MIN_NESTED = 10
SPLIT_MIN_SHARED = 5
SCRIPT_FILE = os.path.realpath(__file__).replace(os.sep, "/")

TOPIC_GUIDANCE = f"""\
Add a one-line topic comment (the first meaningful comment line):
  - Keep it under 120 characters; favor compact keywords over sentences.
  - Do not wrap it: later lines are ignored.
  - It must be within the first {TOPIC_SCAN_LINES} lines.
  - For Python inline metadata, put the topics before # /// script.
  - For Markdown front matter, put a comment before the first YAML field.
  - For Go, put it above the package doc comment, separated by an empty line;
    a "Package x" or "Command x" line is the doc comment, not the topics.
  - Do not group it in license notice. Add an empty line to disambiguate.
  - Omit the filename and generic labels such as "Goal"."""

EXAMPLES = """\
Topic line examples:
  CSS:
    /* task-list panel, filters, task state */
    body { color: #fff; }
  Markdown:
    ---
    # development setup, build, test workflow
    title: Development
    ---
    # User visible title
  Python:
    #!/usr/bin/env python3
    # Copyright 2026 Example Corp. All rights reserved.

    # trace parsing, bottleneck diagnostics, report output
    # /// script
    # dependencies = ["example"]
    # ///
  Go:
    // Copyright 2026 Example Corp. All rights reserved.

    // API response cache, persistent storage, TTL

    // Package cache manages persistent API response caching.
    package cache"""

HELP_EPILOG = f"{TOPIC_GUIDANCE}\n\n{EXAMPLES}"


def get_script_path(git_root: str) -> str:
    """Return the repository-relative script path with forward slashes."""
    return os.path.relpath(SCRIPT_FILE, git_root).replace(os.sep, "/")


def get_git_root() -> str | None:
    """Return the root of the repository containing this script."""
    try:
        result = subprocess.run(
            ["git", "rev-parse", "--show-toplevel"],
            cwd=os.path.dirname(SCRIPT_FILE),
            capture_output=True,
            text=True,
            check=True,
        )
        return result.stdout.strip()
    except (subprocess.CalledProcessError, FileNotFoundError) as e:
        print(f"Error locating git repository: {e}", file=sys.stderr)
        return None


def get_git_files() -> list[str]:
    """Return tracked and non-ignored untracked files, or [] on failure."""
    try:
        result = subprocess.run(
            ["git", "ls-files", "--cached", "--others", "--exclude-standard", "-z"],
            capture_output=True,
            text=True,
            check=True,
        )
        # Git lists unmerged paths once per index stage during a merge or rebase.
        return list(dict.fromkeys(f for f in result.stdout.split("\0") if f and os.path.lexists(f)))
    except (subprocess.CalledProcessError, FileNotFoundError) as e:
        print(f"Error listing git files: {e}", file=sys.stderr)
        return []


def _py_docstring(lines: list[str], i: int) -> str:
    """Extract the topics from a Python triple-quoted docstring starting at lines[i].

    Returns the topics, or "" if none found.
    """
    sline = lines[i].strip()
    quote = sline[:3]
    # Single-line docstring: """text"""
    if sline.endswith(quote) and len(sline) > 6:
        return sline[3:-3].strip()
    # Multi-line: return the first content line.
    content = sline[3:].strip()
    if content:
        return content
    # Opening quotes on their own line; use next non-empty line.
    for j in range(i + 1, len(lines)):
        if lines[j] and lines[j].strip():
            return lines[j].strip()
    return ""


def _c_style_block_comment(lines: list[str], i: int) -> str:
    """Extract the first meaningful line from a C-style block comment."""
    for line_index, line in enumerate(lines[i:]):
        text = line.strip()
        if line_index == 0:
            text = text[2:].strip()
        end = text.find("*/")
        if end >= 0:
            text = text[:end].strip()
        text = text.lstrip("*").strip()
        if text:
            return text
        if end >= 0:
            break
    return ""


def get_topics(filepath: str) -> str | None:
    """Return the topics for a file, or None if not applicable.

    Returns None if the file type has no comment convention (or is explicitly
    excluded). Returns "" if the file supports comments but has no topic line,
    which is treated as an error by callers. A Go doc comment is not a topic line.
    """
    topics = _first_comment(filepath)
    if topics and filepath.endswith(".go") and GO_DOC_COMMENT.match(topics):
        return ""
    return topics


def _first_comment(filepath: str) -> str | None:
    """Return the first meaningful comment line, "" if none, or None if not applicable."""
    # Glob patterns mapping filenames to supported comment styles. None skips the file.
    comment_styles = {
        "*.min.*": None,
        "*.d.ts": None,
        "pnpm-lock.yaml": None,
        "*.c": ("//", "/*"),
        "*.cc": ("//", "/*"),
        "*.cjs": ("//", "/*"),
        "*.cpp": ("//", "/*"),
        "*.css": ("/*",),
        "*.cxx": ("//", "/*"),
        "*.go": ("//", "/*"),
        "*.h": ("//", "/*"),
        "*.hh": ("//", "/*"),
        "*.hpp": ("//", "/*"),
        "*.hxx": ("//", "/*"),
        "*.js": ("//", "/*"),
        "*.kt": ("//", "/*"),
        "*.md": ("#",),
        "*.mjs": ("//", "/*"),
        "*.py": ("#",),
        "*.service": ("#",),
        "*.sh": ("#",),
        "*.swift": ("//", "/*"),
        "*.toml": ("#",),
        "*.ts": ("//", "/*"),
        "*.tsx": ("//", "/*"),
        "*.yaml": ("#",),
        "*.yml": ("#",),
        "Dockerfile*": ("#",),
        "Makefile": ("#",),
    }
    if os.path.islink(filepath):
        return None
    fname = os.path.basename(filepath)
    styles = next(
        (style for pat, style in comment_styles.items() if fnmatch.fnmatch(fname, pat)),
        None,
    )
    if not styles:
        return None  # unrecognised extension or explicitly excluded pattern
    prefix = styles[0]
    with open(filepath, encoding="utf-8") as f:
        lines = [f.readline() for _ in range(TOPIC_SCAN_LINES)]
    in_copyright = False
    for i, line in enumerate(lines):
        if not line:
            break
        sline = line.strip()
        # Metadata comments are not topics; the topic line must precede them.
        if fname.endswith(".py") and sline == "# /// script":
            return ""
        if not sline:
            in_copyright = False
            continue
        if fname.endswith(".py") and sline.startswith(('"""', "'''")):
            return _py_docstring(lines, i)
        if "/*" in styles and sline.startswith("/*"):
            return _c_style_block_comment(lines, i)
        # Skip common directives/metadata that aren't topics.
        if sline.startswith(f"{prefix}go:"):
            continue
        if sline.startswith(f"{prefix} +build"):
            continue
        if sline.startswith(f"{prefix} nolint"):
            continue
        if sline.startswith(f"{prefix} swift-tools-version:"):
            continue
        # Skip YAML front-matter delimiters and shebangs.
        if sline == "---" or sline.startswith("#!"):
            continue
        # Skip copyright headers and their continuation lines (until blank).
        if in_copyright:
            continue
        if " copyright " in sline.lower():
            in_copyright = True
            continue
        if sline.startswith(prefix):
            comment = sline[len(prefix) :].strip()
            if not comment:
                continue
            return comment
        # Hit code before a comment.
        return ""
    return ""


def discover_configs(all_files: list[str]) -> dict[str, set[str]]:
    """Map each AGENTS_INDEX.md to the nearest descendant directories that own an AGENTS_INDEX.md."""
    targets = sorted(f for f in all_files if os.path.basename(f) == INDEX_FILE)
    configs: dict[str, set[str]] = {}
    for target in targets:
        root = os.path.dirname(target)
        prefix = root + "/" if root else ""
        nested = [os.path.dirname(t)[len(prefix) :] for t in targets if t != target and t.startswith(prefix)]
        configs[target] = {d for d in nested if not any(d.startswith(o + "/") for o in nested)}
    return configs


def get_index_ignores(all_files: list[str]) -> dict[str, list[str]]:
    """Read exclusions in directories containing indexed files or their ancestors."""
    directories = {""}
    for filepath in all_files:
        directory = os.path.dirname(filepath)
        while directory and directory not in directories:
            directories.add(directory)
            directory = os.path.dirname(directory)
    ignores: dict[str, list[str]] = {}
    for directory in directories:
        path = os.path.join(directory, ".agents-index-ignore")
        if os.path.exists(path):
            with open(path, encoding="utf-8") as f:
                lines = (line.strip() for line in f)
                ignores[directory] = [line for line in lines if line and not line.startswith("#")]
    return ignores


def is_index_ignored(filepath: str, ignores: dict[str, list[str]]) -> bool:
    """Apply each ancestor's exclusions to a repository-relative path."""
    for directory, patterns in ignores.items():
        if directory and not filepath.startswith(directory + "/"):
            continue
        relative = filepath[len(directory) + 1 :] if directory else filepath
        if any(fnmatch.fnmatch(relative, pattern) for pattern in patterns):
            return True
    return False


def read_heading(target: str) -> str:
    """Return the topic heading of an AGENTS_INDEX.md, or "" when it has none."""
    with open(target, encoding="utf-8") as f:
        first = f.readline().strip()
    return first[2:].strip() if first.startswith("# ") else ""


def generate_index(
    target: str,
    heading: str,
    exclude: set[str],
    all_files: list[str],
    ignored: dict[str, list[str]],
    script_path: str,
) -> tuple[str, list[str], list[str]]:
    """Generate the AGENTS_INDEX.md content for target.

    Returns (content, entries, missing) where entries are the indexed paths and
    missing lists files that support comments but have no topic line.
    """
    root_dir = os.path.dirname(target)
    files_found: list[tuple[str, str]] = []
    missing: list[str] = []
    for filepath in all_files:
        if filepath == target or is_index_ignored(filepath, ignored):
            continue
        if root_dir:
            if not filepath.startswith(root_dir + "/"):
                continue
            relpath = filepath[len(root_dir) + 1 :]
        else:
            relpath = filepath
        if "testdata" in relpath.split("/"):
            continue
        child = next((ex for ex in exclude if relpath.startswith(ex + "/")), None)
        if child is not None:
            # A nested scope surfaces only its own index.
            if relpath != child + "/" + INDEX_FILE:
                continue
            topics = read_heading(filepath)
        else:
            topics = get_topics(filepath)
        if topics is None:
            continue  # file type has no comment convention
        if topics == "":
            missing.append(relpath)
        else:
            files_found.append((relpath, topics))
    files_found.sort()
    lines = [
        f"# {heading}",
        "",
        f"Generated from first-line comments by `{script_path}`. Do not edit below the heading.",
        "",
    ]
    lines.extend(f"- `{path}`: {topics}" for path, topics in files_found)
    return "\n".join(lines) + "\n", [path for path, _ in files_found], missing


def update_index(target: str, content: str, check: bool, script_path: str) -> bool:
    """Write or check target. Returns True if it is out of date in check mode."""
    with open(target, encoding="utf-8") as f:
        if f.read() == content:
            return False
    if check:
        print(f"Error: {target} is out of date. Run {script_path} to fix.", file=sys.stderr)
        return True
    with open(target, "w", encoding="utf-8") as f:
        f.write(content)
    print(f"Updated: {target}")
    return False


def split_candidates(paths: list[str]) -> list[tuple[str, int]]:
    """Return (directory, entry count) pairs that should each own a nested index.

    A chain of single subdirectories collapses to its deepest directory, and a
    directory that would itself be too large yields its own candidates instead,
    unless the entries they leave behind would still be too many.
    """
    counts = collections.Counter(path.split("/", 1)[0] for path in paths if "/" in path)
    candidates: list[tuple[str, int]] = []
    for directory, n in sorted(counts.items()):
        if n < SPLIT_MIN_SHARED:
            continue
        below = [path.split("/", 1)[1] for path in paths if path.startswith(directory + "/")]
        while all("/" in path for path in below) and len({path.split("/", 1)[0] for path in below}) == 1:
            directory += "/" + below[0].split("/", 1)[0]
            below = [path.split("/", 1)[1] for path in below]
        nested = split_candidates(below) if n > SPLIT_MAX_ENTRIES else []
        if nested and n - sum(m for _, m in nested) <= SPLIT_MAX_ENTRIES:
            candidates.extend((f"{directory}/{child}", m) for child, m in nested)
        else:
            candidates.append((directory, n))
    return candidates


def warn_if_large(target: str, entries: list[str]) -> None:
    """Suggest nested indexes for subdirectories that dominate a large index."""
    nested = [path for path in entries if "/" in path]
    if len(entries) <= SPLIT_MAX_ENTRIES or len(nested) < SPLIT_MIN_NESTED:
        return
    shared = split_candidates(entries)
    if not shared:
        return
    print(
        f"Warning: {target} has {len(entries)} entries. Split it with a nested {INDEX_FILE} in:",
        file=sys.stderr,
    )
    for directory, n in shared:
        print(f"  {os.path.join(os.path.dirname(target), directory)}/ ({n} entries)", file=sys.stderr)


def root_agents_links_index() -> bool:
    """Report whether the root AGENTS.md links the root AGENTS_INDEX.md, so agents know to read it."""
    try:
        with open("AGENTS.md", encoding="utf-8") as f:
            return f"]({INDEX_FILE})" in f.read()
    except FileNotFoundError:
        return False


def report_missing_topics(missing: list[str], script_path: str) -> None:
    """Print coding-agent guidance for files missing a topic line."""
    print("Error: the following files are missing a topic line:", file=sys.stderr)
    for filepath in sorted(missing):
        print(f"  {filepath}", file=sys.stderr)
    print(TOPIC_GUIDANCE, file=sys.stderr)
    print(
        f"Run {script_path} --help for examples.",
        file=sys.stderr,
    )


def main() -> int:
    """Parse arguments and update (or check) the file indexes."""
    parser = argparse.ArgumentParser(
        description=__doc__,
        epilog=HELP_EPILOG,
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument(
        "--check",
        action="store_true",
        help="check that indexes are up to date without modifying files (exit 1 if not)",
    )
    args = parser.parse_args()

    git_root = get_git_root()
    if git_root is None:
        return 1
    cwd = os.path.realpath(os.getcwd())
    git_root = os.path.realpath(git_root)
    script_path = get_script_path(git_root)
    if os.path.commonpath((cwd, git_root)) != git_root:
        print("Error: run the indexer from inside its repository.", file=sys.stderr)
        return 1
    scope = os.path.relpath(cwd, git_root).replace(os.sep, "/")
    os.chdir(git_root)
    all_files = get_git_files()
    if not all_files:
        print("No files found in git repository.")
        return 1
    ret = 0
    ignored = get_index_ignores(all_files)
    configs = discover_configs([f for f in all_files if not is_index_ignored(f, ignored)])
    targets = {target: exclude for target, exclude in configs.items() if scope == "." or target.startswith(scope + "/")}
    if not targets:
        print(f"Error: no {INDEX_FILE} found in {scope}.", file=sys.stderr)
        return 1
    all_missing: list[str] = []
    indexes_out_of_date = False
    for target, exclude in targets.items():
        heading = read_heading(target)
        if not heading:
            print(f"Error: {target} must start with a '# ' heading that lists its directory's topics.", file=sys.stderr)
            ret = 1
            continue
        content, entries, missing = generate_index(target, heading, exclude, all_files, ignored, script_path)
        if update_index(target, content, args.check, script_path):
            ret = 1
            indexes_out_of_date = True
        warn_if_large(target, entries)
        all_missing.extend(os.path.join(os.path.dirname(target), m) for m in missing)
    if INDEX_FILE in targets and not root_agents_links_index():
        print(f"Error: AGENTS.md must link [{INDEX_FILE}]({INDEX_FILE}) and say when to read it.", file=sys.stderr)
        ret = 1
    if all_missing:
        report_missing_topics(all_missing, script_path)
        ret = 1
    elif args.check and indexes_out_of_date:
        print(TOPIC_GUIDANCE, file=sys.stderr)
        print(
            f"Run {script_path} --help for examples.",
            file=sys.stderr,
        )
    return ret


if __name__ == "__main__":
    sys.exit(main())
