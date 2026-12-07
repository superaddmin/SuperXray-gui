#!/usr/bin/env python3
"""Scan tracked and unignored untracked files; use --all to include ignored files."""

from __future__ import annotations

import argparse
import os
import pathlib
import re
import subprocess
import sys
from urllib.parse import urlparse
from dataclasses import dataclass


SKIP_DIRS = {
    ".git",
    ".venv",
    "bin",
    "dist",
    "node_modules",
    "playwright-report",
    "release",
    "test-results",
}
DOC_SUFFIXES = {".md", ".txt", ".env", ".toml", ".yaml", ".yml", ".sh", ".conf", ".cfg", ".ini"}
BINARY_KEY_CONTAINER_SUFFIXES = {".jks", ".keystore", ".p12", ".pfx"}
BINARY_PRIVATE_KEY_SUFFIXES = {".pk8"}
TEXT_PRIVATE_KEY_SUFFIXES = {".key", ".pem"}

TEXT_SUFFIXES = {
    "",
    ".cfg",
    ".conf",
    ".crt",
    ".csr",
    ".csv",
    ".env",
    ".example",
    ".go",
    ".html",
    ".ini",
    ".js",
    ".json",
    ".key",
    ".md",
    ".pem",
    ".ps1",
    ".py",
    ".sh",
    ".toml",
    ".ts",
    ".tsv",
    ".txt",
    ".vue",
    ".yaml",
    ".yml",
}


@dataclass(frozen=True)
class Pattern:
    name: str
    regex: re.Pattern[str]
    guidance: str
    suffixes: frozenset[str] | None = None


PATTERNS = [
    Pattern(
        "private-key",
        re.compile(r"-----BEGIN (?:(?:RSA|DSA|EC|OPENSSH|ENCRYPTED) )?PRIVATE KEY-----"),
        "Remove private keys from the repository and rotate the key.",
    ),
    Pattern(
        "github-token",
        re.compile(r"\b(?:gh[pousr]_[A-Za-z0-9_]{30,}|github_pat_[A-Za-z0-9_]{20,})\b"),
        "Remove GitHub tokens and rotate the credential.",
    ),
    Pattern(
        "aws-access-key",
        re.compile(r"\bAKIA[0-9A-Z]{16}\b"),
        "Remove AWS access keys and rotate the credential.",
    ),
    Pattern(
        "openai-api-key",
        re.compile(r"\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}\b"),
        "Remove OpenAI API keys and rotate the credential.",
    ),
    Pattern(
        "subscription-url",
        re.compile(r"https?://[^\s`\"']+/(?:sub|clash|json)/[A-Za-z0-9_-]{8,}", re.I),
        "Replace subscription URLs with placeholders.",
    ),
    Pattern(
        "sub-id",
        re.compile(r"\bsubId[：:\s]+[A-Za-z0-9_-]{10,}\b", re.I),
        "Replace subscription IDs with <SUB_ID>.",
        frozenset(DOC_SUFFIXES),
    ),
    Pattern(
        "client-uuid",
        re.compile(
            r"\b(?:client\s+UUID|uuid)[：:\s]+[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b",
            re.I,
        ),
        "Replace client UUIDs with <CLIENT_UUID>.",
    ),
    Pattern(
        "socks-uri-credential",
        re.compile(r"\bsocks5h?://[^:\s/@]+:[^@\s/]+@[A-Za-z0-9.-]+:\d{2,5}\b", re.I),
        "Replace proxy URIs with host/user/password placeholders.",
    ),
    Pattern(
        "proxy-credential-tuple",
        re.compile(r"\b(?:\d{1,3}\.){3}\d{1,3}:\d{2,5}:[A-Za-z0-9._-]{6,}:[A-Za-z0-9._-]{6,}\b"),
        "Replace host:port:user:password proxy tuples with placeholders.",
    ),
    Pattern(
        "explicit-proxy-password",
        re.compile(r"^\s*(?:[-*]\s*)?password[：:\s]+[`'\"]?[A-Za-z0-9._!@#$%^&*+=-]{8,}[`'\"]?\s*$", re.I),
        "Do not store real proxy or service passwords in docs/scripts.",
        frozenset(DOC_SUFFIXES),
    ),
]


def git_files(root: pathlib.Path) -> list[pathlib.Path]:
    output = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"], cwd=root
    )
    return [root / os.fsdecode(name) for name in output.split(b"\0") if name]


def all_files(root: pathlib.Path) -> list[pathlib.Path]:
    paths = []
    for directory, children, names in os.walk(root):
        children[:] = [child for child in children if child not in SKIP_DIRS]
        paths.extend(pathlib.Path(directory) / name for name in names)
    return paths


def should_scan(root: pathlib.Path, path: pathlib.Path) -> bool:
    try:
        rel = path.relative_to(root)
    except ValueError:
        return False
    if any(part in SKIP_DIRS for part in rel.parts):
        return False
    rel_posix = rel.as_posix()
    if rel_posix == "scripts/secret_scan.py":
        return False
    suffix = path.suffix.lower()
    is_dotenv = path.name.startswith(".env") and not path.name.endswith(".example")
    return (
        is_dotenv
        or suffix in TEXT_SUFFIXES
        or suffix in BINARY_KEY_CONTAINER_SUFFIXES
        or suffix in BINARY_PRIVATE_KEY_SUFFIXES
    )


def scan_file(root: pathlib.Path, path: pathlib.Path) -> list[str]:
    if path.is_symlink() or not path.is_file():
        return []
    rel = path.relative_to(root).as_posix()
    suffix = path.suffix.lower()
    if suffix in BINARY_KEY_CONTAINER_SUFFIXES:
        return [
            f"{rel}: binary-key-container: Remove binary key containers from the repository "
            "and rotate contained credentials."
        ]
    if suffix in BINARY_PRIVATE_KEY_SUFFIXES:
        return [binary_key_material_finding(rel)]
    try:
        text = path.read_text(encoding="utf-8")
    except UnicodeDecodeError:
        if suffix in TEXT_PRIVATE_KEY_SUFFIXES:
            return [binary_key_material_finding(rel)]
        return []
    findings: list[str] = []
    is_doc_like = (path.suffix.lower() in DOC_SUFFIXES) or path.name.startswith(".env")
    for lineno, line in enumerate(text.splitlines(), start=1):
        for pattern in PATTERNS:
            if pattern.suffixes is not None and not is_doc_like:
                continue
            if pattern.name == "private-key" and private_key_looks_like_fixture(line):
                continue
            if pattern.name in {"subscription-url", "socks-uri-credential"}:
                if any(not uri_looks_like_fixture(match.group()) for match in pattern.regex.finditer(line)):
                    findings.append(f"{rel}:{lineno}: {pattern.name}: {pattern.guidance}")
                continue
            if pattern.name in {"sub-id", "explicit-proxy-password"} and re.search(r"<[A-Z0-9_]+>", line):
                continue
            if pattern.regex.search(line):
                findings.append(f"{rel}:{lineno}: {pattern.name}: {pattern.guidance}")
    return findings


def binary_key_material_finding(rel: str) -> str:
    return (
        f"{rel}: binary-key-material: Remove binary private key material from the repository "
        "and rotate the key."
    )


def private_key_looks_like_fixture(line: str) -> bool:
    match = re.search(
        r"-----BEGIN (?P<label>(?:(?:RSA|DSA|EC|OPENSSH|ENCRYPTED) )?PRIVATE KEY)-----"
        r"(?P<payload>.*?)-----END (?P=label)-----",
        line,
    )
    if not match:
        return False
    payload = re.sub(r"[^A-Za-z0-9+/=]", "", match.group("payload"))
    return payload == "MIIB"


def uri_looks_like_fixture(uri: str) -> bool:
    if "<" in uri:
        return True
    try:
        parsed = urlparse(uri)
        host = parsed.hostname or ""
    except ValueError:
        return False
    if host in {"localhost", "example.com", "example.org"} or host.endswith((".example.com", ".example.org")):
        return True
    if re.fullmatch(r"(?:10\.\d+|127\.\d+|192\.168)\.\d+\.\d+", host):
        return True
    return (
        parsed.scheme in {"socks5", "socks5h"}
        and parsed.username in {"user", "username", "test"}
        and parsed.password in {"pass", "password", "secret", "test"}
    )


def find_root(start: pathlib.Path) -> pathlib.Path:
    for candidate in [start, *start.parents]:
        if (candidate / ".git").exists() and (candidate / "go.mod").exists():
            return candidate
    raise RuntimeError("could not find repository root")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Scan workspace text files for high-risk secrets.")
    parser.add_argument("--all", action="store_true", help="Scan all non-skipped files, including ignored files.")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    root = find_root(pathlib.Path.cwd().resolve())
    files = all_files(root) if args.all else git_files(root)
    findings: list[str] = []
    for path in files:
        if should_scan(root, path):
            findings.extend(scan_file(root, path))
    if findings:
        print("Secret scan failed. High-risk findings:")
        for finding in findings:
            print(f"- {finding}")
        return 1
    scope = "all non-skipped workspace files" if args.all else "tracked and unignored untracked files"
    print(f"PASS: no high-risk secrets found in {scope}.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
