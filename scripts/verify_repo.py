#!/usr/bin/env python3
"""Repository hardening checks: ASCII dashes, secrets, local paths, links, and Docker hygiene.

Private terms (personal email, employer, private project names) must never be listed in this
public file. Put them one per line in a gitignored ``.private-denylist`` at the repo root, or point
``PERCUSS_TARGETS_PRIVATE_DENYLIST`` at such a file. CI has no denylist, so that part runs locally.
A line containing ``hygiene-allow`` is exempt from the email and URL-credential checks.
"""

from __future__ import annotations

import os
import re
import sys
from pathlib import Path
from urllib.parse import unquote

REPO_ROOT = Path(__file__).resolve().parents[1]

_SKIP_DIRS = {
    ".git",
    ".venv",
    "venv",
    "__pycache__",
    ".pytest_cache",
    ".ruff_cache",
    ".mypy_cache",
    "bin",
    "results",
    "tmp",
}
_TEXT_SUFFIXES = {
    ".go",
    ".py",
    ".md",
    ".json",
    ".toml",
    ".txt",
    ".sh",
    ".yml",
    ".yaml",
}
_TEXT_FILENAMES = {"Dockerfile", "CODEOWNERS", "LICENSE", ".dockerignore"}
_LONG_DASHES = ("\u2014", "\u2013")

# Constructed so this file does not match its own secret/path patterns.
_LOCAL_PATH_RE = re.compile(r"/(?:home|Users)/[A-Za-z0-9._-]+")
_SECRET_RES = (
    re.compile(r"\b" + "sk" + r"-[A-Za-z0-9_-]{16,}"),
    re.compile(r"\b" + "ghp" + r"_[A-Za-z0-9]{20,}"),
    re.compile(r"\b" + "gho" + r"_[A-Za-z0-9]{20,}"),
    re.compile(r"\b" + "AI" + r"za[0-9A-Za-z_-]{20,}"),
    re.compile("PRIVATE" + " KEY"),
    re.compile(r"\b" + "AK" + r"IA[0-9A-Z]{16}\b"),
    re.compile(r"\b" + "xo" + r"x[abprs]-[A-Za-z0-9-]{10,}"),
    re.compile(r"\b" + "github" + r"_pat_[A-Za-z0-9_]{20,}"),
    re.compile("Bear" + r"er\s+[A-Za-z0-9._~+/-]{20,}=*"),
)
_ALLOW_MARKER = "hygiene" + "-allow"
_EMAIL_RE = re.compile(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}")
_ALLOWED_EMAIL_RE = re.compile(
    r"@(?:example\.(?:com|org|net)|[A-Za-z0-9.-]*noreply[A-Za-z0-9.-]*)$", re.IGNORECASE
)
_URL_CREDENTIALS_RE = re.compile(r"[A-Za-z][A-Za-z0-9+.-]*://[^/\s:@]+:[^/\s@]+@")
_MACHINE_LINK_RES = (
    re.compile("fi" + r"le://(?:/[A-Za-z0-9~_.-]|[A-Za-z]:|[A-Za-z0-9.-]+/)"),
    re.compile(r"\b[A-Za-z]:\\(?:Users|Documents and Settings)\\[A-Za-z0-9._-]+"),
)
_PRIVATE_DENYLIST_ENV = "PERCUSS_TARGETS_PRIVATE_DENYLIST"
_PRIVATE_DENYLIST_FILE = REPO_ROOT / ".private-denylist"

_MD_LINK_RE = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)(?:\s+\"[^\"]*\")?\)")
_HEADING_RE = re.compile(r"^(#{1,6})\s+(.+?)\s*#*$")


def _iter_repo_text_files() -> list[Path]:
    files: list[Path] = []
    for path in sorted(REPO_ROOT.rglob("*")):
        if not path.is_file() or path.is_symlink():
            continue
        if any(part in _SKIP_DIRS for part in path.relative_to(REPO_ROOT).parts):
            continue
        if path.suffix in _TEXT_SUFFIXES or path.name in _TEXT_FILENAMES:
            files.append(path)
    return files


def _iter_markdown_files() -> list[Path]:
    files: list[Path] = []
    for path in sorted(REPO_ROOT.rglob("*.md")):
        if not path.is_file() or path.is_symlink():
            continue
        if any(part in _SKIP_DIRS for part in path.relative_to(REPO_ROOT).parts):
            continue
        files.append(path)
    return files


def _load_private_terms() -> tuple[str, ...]:
    env = os.environ.get(_PRIVATE_DENYLIST_ENV)
    path = Path(env) if env else _PRIVATE_DENYLIST_FILE
    if not path.is_file():
        return ()
    terms: list[str] = []
    for raw in path.read_text(encoding="utf-8").splitlines():
        term = raw.strip()
        if term and not term.startswith("#"):
            terms.append(term.lower())
    return tuple(terms)


def _scan_line_for_private_info(line: str, private_terms: tuple[str, ...]) -> list[str]:
    findings: list[str] = []
    allowed = _ALLOW_MARKER in line
    if not allowed:
        if _URL_CREDENTIALS_RE.search(line):
            findings.append("credentials in URL")
        without_urls = _URL_CREDENTIALS_RE.sub("", line)
        findings.extend(
            f"email {m.group(0)}"
            for m in _EMAIL_RE.finditer(without_urls)
            if not _ALLOWED_EMAIL_RE.search(m.group(0))
        )
    findings.extend("local machine link" for pattern in _MACHINE_LINK_RES if pattern.search(line))
    lower = line.lower()
    findings.extend(
        f"private term #{i + 1}" for i, term in enumerate(private_terms) if term in lower
    )
    return findings


def _strip_fenced_blocks(text: str) -> list[str]:
    lines: list[str] = []
    in_fence = False
    fence_char = ""
    for line in text.splitlines():
        stripped = line.lstrip()
        if not in_fence and (stripped.startswith("```") or stripped.startswith("~~~")):
            in_fence = True
            fence_char = stripped[:3]
            continue
        if in_fence and stripped.startswith(fence_char):
            in_fence = False
            fence_char = ""
            continue
        if not in_fence:
            lines.append(line)
    return lines


def _github_slug(heading: str) -> str:
    cleaned = re.sub(r"`([^`]*)`", r"\1", heading)
    cleaned = re.sub(r"\[([^\]]+)\]\([^)]+\)", r"\1", cleaned)
    cleaned = cleaned.strip().lower()
    cleaned = re.sub(r"[^\w\s-]", "", cleaned, flags=re.UNICODE)
    cleaned = re.sub(r"\s", "-", cleaned)
    return cleaned


def _heading_anchors(md_file: Path) -> set[str]:
    anchors: set[str] = set()
    counts: dict[str, int] = {}
    for line in _strip_fenced_blocks(md_file.read_text(encoding="utf-8")):
        match = _HEADING_RE.match(line)
        if match is None:
            continue
        base = _github_slug(match.group(2))
        seen = counts.get(base, 0)
        counts[base] = seen + 1
        anchors.add(base if seen == 0 else f"{base}-{seen}")
    return anchors


def check_hygiene(text_files: list[Path]) -> list[str]:
    errors: list[str] = []
    private_terms = _load_private_terms()
    for path in text_files:
        rel = path.relative_to(REPO_ROOT)
        text = path.read_text(encoding="utf-8")
        for lineno, line in enumerate(text.splitlines(), start=1):
            if any(dash in line for dash in _LONG_DASHES):
                errors.append(f"long dash (use ASCII '-'): {rel}:{lineno}")
            for match in _LOCAL_PATH_RE.finditer(line):
                token = match.group(0)
                if "<" not in token and ">" not in token:
                    errors.append(f"local path {token!r}: {rel}:{lineno}")
            for pattern in _SECRET_RES:
                if pattern.search(line):
                    errors.append(f"secret-like pattern {pattern.pattern!r}: {rel}:{lineno}")
            for label in _scan_line_for_private_info(line, private_terms):
                errors.append(f"{label}: {rel}:{lineno}")
    return errors


def check_markdown_links(md_files: list[Path]) -> list[str]:
    errors: list[str] = []
    anchor_cache: dict[Path, set[str]] = {}
    for md_file in md_files:
        rel = md_file.relative_to(REPO_ROOT)
        for line in _strip_fenced_blocks(md_file.read_text(encoding="utf-8")):
            for match in _MD_LINK_RE.finditer(line):
                target = match.group(1)
                if target.startswith(("http://", "https://", "mailto:", "file://")):
                    continue
                path_part, _, fragment = target.partition("#")
                dest = md_file if not path_part else (md_file.parent / unquote(path_part)).resolve()
                if not dest.exists():
                    errors.append(f"broken link {target!r}: {rel}")
                    continue
                if fragment and dest.is_file() and dest.suffix == ".md":
                    anchors = anchor_cache.setdefault(dest, _heading_anchors(dest))
                    if fragment not in anchors:
                        errors.append(f"missing anchor {target!r}: {rel}")
    return errors


def check_container_hygiene() -> list[str]:
    errors: list[str] = []
    required_entries = {"key", "docs", "*.md"}
    for dockerfile in sorted(REPO_ROOT.glob("*/Dockerfile")):
        target_dir = dockerfile.parent
        dockerignore = target_dir / ".dockerignore"
        rel_target = target_dir.relative_to(REPO_ROOT)
        if not dockerignore.is_file():
            errors.append(f"missing .dockerignore alongside Dockerfile: {rel_target}")
            continue
        lines = {
            ln.strip().rstrip("/")
            for ln in dockerignore.read_text(encoding="utf-8").splitlines()
            if ln.strip() and not ln.strip().startswith("#")
        }
        missing = sorted(req for req in required_entries if req not in lines)
        if missing:
            errors.append(
                f".dockerignore in {rel_target} missing required exclusions: {', '.join(missing)}"
            )
    return errors


def main() -> int:
    text_files = _iter_repo_text_files()
    md_files = _iter_markdown_files()

    errors: list[str] = []
    errors.extend(check_hygiene(text_files))
    errors.extend(check_markdown_links(md_files))
    errors.extend(check_container_hygiene())

    if errors:
        print("Repository verification failed:", file=sys.stderr)
        for err in errors:
            print(f"  - {err}", file=sys.stderr)
        return 1

    print(
        f"Verified {len(text_files)} text files, {len(md_files)} markdown files, "
        "and container hygiene rules."
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
