#!/usr/bin/env python3
"""Release readiness gate for SuperXray-gui."""

from __future__ import annotations

import argparse
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tempfile
import tomllib


SEMVER = re.compile(r"^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$")
TAG_SEMVER = re.compile(r"^v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?$")
SECRET_PATTERNS = [
    re.compile(r"AKIA[0-9A-Z]{16}"),
    re.compile(r"ghp_[A-Za-z0-9_]{30,}"),
    re.compile(r"github_pat_[A-Za-z0-9_]{20,}"),
    re.compile(r"sk-[A-Za-z0-9]{20,}"),
    re.compile(r"-----BEGIN (?:RSA|DSA|EC|OPENSSH) PRIVATE KEY-----"),
]
SHELL_SCRIPTS = [
    "install.sh",
    "x-ui.sh",
    "update.sh",
    "DockerEntrypoint.sh",
    "DockerInit.sh",
    "scripts/gateway-egress-validate.sh",
    "tests/ops-scripts.sh",
]


def version_reference_pattern(version: str) -> str:
    escaped = re.escape(version)
    return rf"(^|[^0-9A-Za-z.])v?{escaped}([^0-9A-Za-z-]|$)"


HISTORICAL_VERSION_DOC_PREFIXES = (
    "docs/superpowers/",
    "docs/repository-audit-",
    "docs/upstream-",
)


def filter_allowed_stale_version_references(grep_output: str) -> str:
    """Keep stale SuperXray references while allowing historical and upstream records."""
    findings: list[str] = []
    for line in grep_output.splitlines():
        if line.startswith(HISTORICAL_VERSION_DOC_PREFIXES):
            continue
        is_upstream_policy = line.startswith("docs/upstream-sync-policy.md:")
        is_3x_ui_reference = re.search(r"\b(?:MHSanaei/)?3x-ui\b", line, re.IGNORECASE)
        if is_upstream_policy and is_3x_ui_reference:
            continue
        findings.append(line)
    return "\n".join(findings)


class Gate:
    def __init__(self, root: pathlib.Path, args: argparse.Namespace) -> None:
        self.root = root
        self.args = args
        self.failures: list[str] = []
        self.warnings: list[str] = []
        self.env = os.environ.copy()
        go_bin = self._go_bin()
        if go_bin:
            self.env["PATH"] = str(go_bin) + os.pathsep + self.env.get("PATH", "")
        mingw_bin = pathlib.Path(r"C:\msys64\mingw64\bin")
        if mingw_bin.exists():
            self.env["PATH"] = str(mingw_bin) + os.pathsep + self.env.get("PATH", "")

    def _go_bin(self) -> pathlib.Path | None:
        try:
            result = subprocess.run(
                ["go", "env", "GOPATH"],
                cwd=self.root,
                text=True,
                encoding="utf-8",
                errors="replace",
                capture_output=True,
                check=True,
                env=os.environ.copy(),
            )
            return pathlib.Path(result.stdout.strip()) / "bin"
        except Exception:
            return None

    def run(self) -> int:
        if self.args.metadata_only:
            checks = [
                self.check_release_metadata,
                self.check_project_go_version_metadata,
                self.check_openapi_generated_metadata,
            ]
        else:
            checks = [
                self.check_clean_worktree,
                self.check_release_metadata,
                self.check_project_go_version_metadata,
                self.check_openapi_generated_metadata,
                self.check_repository_secret_scan,
                self.check_workflows,
                self.check_actionlint,
                self.check_go_mod_tidy,
                self.check_go_format,
                self.check_shell_syntax,
                self.check_translations,
                self.check_go_vet,
                self.check_staticcheck,
                self.check_tests,
                self.check_race_tests,
                self.check_govulncheck,
                self.check_gosec,
                self.check_binary_version,
                self.check_secret_patterns,
            ]
        for check in checks:
            name = check.__name__.replace("check_", "")
            print(f"==> {name}")
            try:
                check()
            except Exception as exc:  # noqa: BLE001 - gate should continue and summarize all blockers.
                self.failures.append(f"{name}: {exc}")
                print(f"FAIL {name}: {exc}")
        self.print_summary()
        return 1 if self.failures else 0

    def command(self, command: list[str], *, capture: bool = False) -> str:
        result = subprocess.run(
            command,
            cwd=self.root,
            text=True,
            encoding="utf-8",
            errors="replace",
            capture_output=capture,
            env=self.env,
        )
        if result.returncode != 0:
            output = (result.stdout or "") + (result.stderr or "")
            raise RuntimeError(f"{' '.join(command)} failed with {result.returncode}\n{output[-4000:]}")
        return result.stdout if capture else ""

    def ensure_tool(self, name: str, install: list[str] | None = None) -> str:
        found = shutil.which(name, path=self.env.get("PATH"))
        if found:
            return found
        if install and self.args.install_tools:
            self.command(install)
            found = shutil.which(name, path=self.env.get("PATH"))
            if found:
                return found
        raise RuntimeError(f"required tool not found: {name}")

    def bash(self) -> str:
        candidates = [
            r"C:\msys64\usr\bin\bash.exe",
            r"C:\Program Files\Git\bin\bash.exe",
            r"C:\Program Files\Git\usr\bin\bash.exe",
            "/usr/bin/bash",
            "/bin/bash",
            shutil.which("bash", path=self.env.get("PATH")),
        ]
        for candidate in candidates:
            if candidate and pathlib.Path(candidate).exists():
                return candidate
        raise RuntimeError("bash not found")

    def check_clean_worktree(self) -> None:
        if self.args.allow_dirty:
            self.warnings.append("dirty worktree allowed by --allow-dirty")
            return
        status = self.command(["git", "status", "--porcelain"], capture=True)
        if status.strip():
            raise RuntimeError("working tree has uncommitted changes")

    def version(self) -> str:
        version = (self.root / "config" / "version").read_text(encoding="utf-8").strip()
        if not SEMVER.match(version):
            raise RuntimeError(f"config/version is not semantic version: {version}")
        return version

    def release_tag(self) -> str | None:
        if self.args.tag:
            return self.args.tag
        if os.environ.get("GITHUB_REF_TYPE") == "tag":
            return os.environ.get("GITHUB_REF_NAME")
        ref = os.environ.get("GITHUB_REF", "")
        if ref.startswith("refs/tags/"):
            return ref.removeprefix("refs/tags/")
        return None

    def check_release_metadata(self) -> None:
        version = self.version()
        changelog = self.root / "CHANGELOG.md"
        if not changelog.exists():
            raise RuntimeError("CHANGELOG.md is missing")
        changelog_text = changelog.read_text(encoding="utf-8")
        if f"## [{version}]" not in changelog_text:
            raise RuntimeError(f"CHANGELOG.md missing section ## [{version}]")
        changelog_versions = re.findall(r"^## \[([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)\]", changelog_text, re.M)
        stale_versions = [entry for entry in changelog_versions if entry != version]
        if stale_versions:
            stale_pattern = "|".join(version_reference_pattern(entry) for entry in stale_versions)
            stale_result = subprocess.run(
                [
                    "git",
                    "grep",
                    "-n",
                    "-E",
                    stale_pattern,
                    "--",
                    "README*.md",
                    "docs",
                    ".github",
                    "config",
                    ":(exclude)docs/superpowers/reports/**",
                ],
                cwd=self.root,
                text=True,
                encoding="utf-8",
                errors="replace",
                capture_output=True,
                env=self.env,
            )
            if stale_result.returncode not in (0, 1):
                raise RuntimeError(stale_result.stderr or stale_result.stdout)
            stale = stale_result.stdout
            stale = filter_allowed_stale_version_references(stale)
            if stale.strip():
                raise RuntimeError(f"stale version references found:\n{stale}")
        tag = self.release_tag()
        if tag:
            if not TAG_SEMVER.match(tag):
                raise RuntimeError(f"release tag is not semantic: {tag}")
            if tag.removeprefix("v") != version:
                raise RuntimeError(f"tag {tag} does not match config/version {version}")

    def check_project_go_version_metadata(self) -> None:
        go_mod = self.root / "go.mod"
        project_toml = self.root / ".codex" / "project.toml"
        if not go_mod.exists():
            raise RuntimeError("go.mod is missing")
        if not project_toml.exists():
            raise RuntimeError(".codex/project.toml is missing")

        go_mod_text = go_mod.read_text(encoding="utf-8")
        match = re.search(r"(?m)^go\s+([0-9]+(?:\.[0-9]+){1,2})\s*$", go_mod_text)
        if not match:
            raise RuntimeError("go.mod missing go directive")
        go_mod_version = match.group(1)

        project = tomllib.loads(project_toml.read_text(encoding="utf-8"))
        project_version = (
            project.get("stack", {})
            .get("backend", {})
            .get("version")
        )
        if project_version != go_mod_version:
            raise RuntimeError(
                f"Go version drift: go.mod uses {go_mod_version}, "
                f".codex/project.toml stack.backend.version uses {project_version!r}"
            )

    def check_openapi_generated_metadata(self) -> None:
        source = self.root / "docs" / "openapi" / "panel-api.yaml"
        committed = self.root / "frontend" / "public" / "openapi.json"
        embedded = self.root / "web" / "ui" / "openapi.json"
        tool = self.root / "tools" / "openapiexport" / "main.go"
        for path in (source, committed, tool):
            if not path.exists():
                raise RuntimeError(f"{path.relative_to(self.root)} is missing")

        with tempfile.TemporaryDirectory() as temp_dir:
            generated = pathlib.Path(temp_dir) / "openapi.json"
            self.command(
                [
                    "go",
                    "run",
                    "./tools/openapiexport",
                    "-in",
                    str(source.relative_to(self.root)),
                    "-out",
                    str(generated),
                    "-version-file",
                    "config/version",
                ]
            )
            committed_doc = json.loads(committed.read_text(encoding="utf-8"))
            generated_doc = json.loads(generated.read_text(encoding="utf-8"))

        if committed_doc != generated_doc:
            raise RuntimeError(
                "frontend/public/openapi.json is stale; run "
                "`cd frontend; npm run gen:openapi` and commit the generated file"
            )
        if embedded.exists():
            embedded_doc = json.loads(embedded.read_text(encoding="utf-8"))
            if embedded_doc != generated_doc:
                raise RuntimeError(
                    "web/ui/openapi.json is stale; run "
                    "`cd frontend; npm run build` and update web/ui"
                )

    def check_workflows(self) -> None:
        release = self._read(".github/workflows/release.yml")
        docker = self._read(".github/workflows/docker.yml")
        arm64 = self._read(".github/workflows/test-arm64.yml")
        codeql = self._read(".github/workflows/codeql.yml")
        required_release_tokens = [
            "v*.*.*",
            "Validate release metadata",
            "Run secret scan",
            "python scripts/secret_scan.py",
            "Run OpenAPI contract gate",
            "TestV1OpenAPIRoutesStayInSyncWithGoRoutes|TestV1OpenAPIResponseContract|TestV1OpenAPIIncludesMetricsEndpoint",
            "Generate release notes",
            '$0 ~ "^## \\\\[" version "\\\\]([[:space:]]|$)"',
            "id: release_notes",
            "body: ${{ steps.release_notes.outputs.body }}",
            ".codex/**",
            ".github/agentic-workflows/**",
            "release_gate.py --ci --metadata-only",
            "scripts/**",
            "actions/setup-go",
            "gcc-aarch64-linux-gnu",
            "GOARCH=\"$goarch\"",
            "x-ui-linux-${{ matrix.platform }}.tar.gz",
            "- amd64",
            "- arm64",
        ]
        for token in required_release_tokens:
            if token not in release:
                raise RuntimeError(f"release.yml missing required token: {token}")
        forbidden_release_tokens = [
            "build-windows",
            "windows-latest",
            "BOOTLIN_ARCH",
            "- armv7",
            "- armv6",
            "- armv5",
            "- 386",
            "- s390x",
        ]
        for token in forbidden_release_tokens:
            if token in release:
                raise RuntimeError(f"release.yml contains unsupported release target/toolchain: {token}")
        for token in ["linux/amd64", "linux/arm64"]:
            if token not in docker:
                raise RuntimeError(f"docker.yml missing platform: {token}")
        if "ghcr.io/superaddmin/superxray-gui" not in docker:
            raise RuntimeError("docker.yml must publish the lower-case GHCR image name")
        dockerfile = self._read("Dockerfile")
        if 'chmod +x DockerInit.sh && ./DockerInit.sh "$TARGETARCH"' not in dockerfile:
            raise RuntimeError("Dockerfile must chmod DockerInit.sh before executing it in buildx")
        forbidden_docker_tokens = [
            "DOCKER_HUB_TOKEN",
            "hsanaeii/" + "3x" + "-ui",
        ]
        for token in forbidden_docker_tokens:
            if token in docker:
                raise RuntimeError("docker.yml must not require Docker Hub credentials for releases")
        if "platform linux/arm64" not in arm64:
            raise RuntimeError("test-arm64.yml must verify arm64 under QEMU")
        if "gcc-aarch64-linux-gnu" not in arm64:
            raise RuntimeError("test-arm64.yml must cross-compile arm64 with gcc-aarch64-linux-gnu")
        if re.search(r"golang:\d+\.\d+(?:\.\d+)?-alpine", arm64):
            raise RuntimeError("test-arm64.yml must not compile Go inside the emulated arm64 container")
        if "github/codeql-action/analyze" not in codeql:
            raise RuntimeError("codeql.yml must run CodeQL analysis")
        codeql_lines = codeql.splitlines()
        try:
            push_index = codeql_lines.index("  push:")
        except ValueError as exc:
            raise RuntimeError("codeql.yml must run CodeQL analysis on branch pushes") from exc
        push_block: list[str] = []
        for line in codeql_lines[push_index + 1 :]:
            if line.strip() and not line.startswith("    "):
                break
            push_block.append(line)
        if "    branches:" not in push_block or '      - "**"' not in push_block:
            raise RuntimeError("codeql.yml must run CodeQL analysis on branch pushes")
        agentic = self._read(".github/agentic-workflows/release.md")
        required_agentic_tokens = [
            "GitHub Agentic Workflow: Release",
            "release_gate.py",
            "vX.Y.Z",
            "x-ui-linux-amd64.tar.gz",
            "x-ui-linux-arm64.tar.gz",
            "ghcr.io/superaddmin/superxray-gui",
            "--force-with-lease",
        ]
        for token in required_agentic_tokens:
            if token not in agentic:
                raise RuntimeError(f"release agentic workflow missing required token: {token}")
        copilot = self._read(".github/copilot-instructions.md")
        if ".github/agentic-workflows/release.md" not in copilot:
            raise RuntimeError("copilot instructions must link to the release agentic workflow")

    def check_repository_secret_scan(self) -> None:
        scanner = self.root / "scripts" / "secret_scan.py"
        if not scanner.exists():
            raise RuntimeError("scripts/secret_scan.py is missing")
        self.command([sys.executable, str(scanner)])

    def _read(self, relative: str) -> str:
        path = self.root / relative
        if not path.exists():
            raise RuntimeError(f"missing {relative}")
        return path.read_text(encoding="utf-8")

    def check_go_mod_tidy(self) -> None:
        self.command(["go", "mod", "tidy", "-diff"])

    def check_actionlint(self) -> None:
        self.ensure_tool(
            "actionlint",
            ["go", "install", "github.com/rhysd/actionlint/cmd/actionlint@latest"],
        )
        self.command(["actionlint"])

    def project_go_packages(self) -> list[str]:
        output = self.command(["go", "list", "./..."], capture=True)
        packages = [pkg for pkg in output.splitlines() if pkg and "/node_modules/" not in pkg]
        if not packages:
            raise RuntimeError("go list returned no project packages")
        return packages

    def project_go_files(self) -> list[str]:
        output = self.command(["git", "ls-files", "*.go"], capture=True)
        return [line for line in output.splitlines() if line]

    def check_go_format(self) -> None:
        files = self.project_go_files()
        if not files:
            return
        output = self.command(["gofmt", "-l", *files], capture=True)
        if output.strip():
            raise RuntimeError(f"unformatted Go files:\n{output}")

    def check_shell_syntax(self) -> None:
        bash = self.bash()
        for script in SHELL_SCRIPTS:
            self.check_shell_file_format(script)
            self.command([bash, "-n", script])

    def check_shell_file_format(self, script: str) -> None:
        data = (self.root / script).read_bytes()
        if data.startswith(b"\xef\xbb\xbf"):
            raise RuntimeError(f"{script} must be UTF-8 without BOM so Linux can read the shebang")
        if b"\r" in data:
            raise RuntimeError(f"{script} must use LF line endings, not CRLF")

    def check_translations(self) -> None:
        for path in sorted((self.root / "web" / "translation").glob("*.toml")):
            tomllib.loads(path.read_text(encoding="utf-8"))

    def check_go_vet(self) -> None:
        self.command(["go", "vet", *self.project_go_packages()])

    def check_staticcheck(self) -> None:
        self.ensure_tool(
            "staticcheck",
            ["go", "install", "honnef.co/go/tools/cmd/staticcheck@latest"],
        )
        self.command(["staticcheck", *self.project_go_packages()])

    def check_tests(self) -> None:
        self.command(["go", "test", *self.project_go_packages()])

    def check_race_tests(self) -> None:
        self.command(["go", "test", "-race", *self.project_go_packages()])

    def check_govulncheck(self) -> None:
        self.ensure_tool(
            "govulncheck",
            ["go", "install", "golang.org/x/vuln/cmd/govulncheck@latest"],
        )
        self.command(["govulncheck", *self.project_go_packages()])

    def check_gosec(self) -> None:
        self.ensure_tool(
            "gosec",
            ["go", "install", "github.com/securego/gosec/v2/cmd/gosec@latest"],
        )
        self.command(["gosec", "-quiet", *self.project_go_packages()])

    def check_binary_version(self) -> None:
        version = self.version()
        suffix = ".exe" if os.name == "nt" else ""
        with tempfile.TemporaryDirectory() as temp_dir:
            output = pathlib.Path(temp_dir) / f"superxray-gui-verify{suffix}"
            self.command(["go", "build", "-ldflags=-s -w", "-o", str(output), "main.go"])
            reported = subprocess.run(
                [str(output), "-v"],
                cwd=self.root,
                text=True,
                encoding="utf-8",
                errors="replace",
                capture_output=True,
                env=self.env,
                check=True,
            ).stdout.strip()
        if reported != version:
            raise RuntimeError(f"binary reports {reported}, expected {version}")

    def check_secret_patterns(self) -> None:
        include_suffixes = {
            ".go",
            ".sh",
            ".yml",
            ".yaml",
            ".md",
            ".toml",
            ".json",
            ".env",
            ".example",
            ".ps1",
        }
        excluded_dirs = {".git", "dist", "log", "node_modules"}
        raw_paths = self.command(
            ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
            capture=True,
        )
        findings: list[str] = []
        for rel_name in raw_paths.split("\0"):
            if not rel_name:
                continue
            path = self.root / rel_name
            if not path.is_file():
                continue
            if any(part in excluded_dirs for part in path.relative_to(self.root).parts):
                continue
            is_dotenv = path.name.startswith(".env") and not path.name.endswith(".example")
            if path.name == "SuperXray-gui" or (
                not is_dotenv and path.suffix.lower() not in include_suffixes
            ):
                continue
            try:
                text = path.read_text(encoding="utf-8")
            except UnicodeDecodeError:
                continue
            for pattern in SECRET_PATTERNS:
                if pattern.search(text):
                    findings.append(str(path.relative_to(self.root)))
        if findings:
            raise RuntimeError("possible secrets found in: " + ", ".join(sorted(set(findings))))

    def print_summary(self) -> None:
        print("\nRelease gate summary")
        print("====================")
        if self.warnings:
            print("Warnings:")
            for warning in self.warnings:
                print(f"- {warning}")
        if self.failures:
            print("Failures:")
            for failure in self.failures:
                print(f"- {failure}")
        else:
            print("PASS: repository satisfies the SuperXray release gate.")


def find_root(start: pathlib.Path) -> pathlib.Path:
    for candidate in [start, *start.parents]:
        if (candidate / "go.mod").exists() and (candidate / ".github" / "workflows").exists():
            return candidate
    raise RuntimeError("could not find SuperXray-gui repository root")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Run SuperXray-gui release readiness checks.")
    parser.add_argument("--ci", action="store_true", help="Run in CI mode; currently informational.")
    parser.add_argument("--install-tools", action="store_true", help="Install govulncheck/gosec when missing.")
    parser.add_argument("--allow-dirty", action="store_true", help="Allow uncommitted changes while developing.")
    parser.add_argument("--metadata-only", action="store_true", help="Run only release metadata checks.")
    parser.add_argument("--tag", help="Release tag to validate, for example v2.9.4.")
    return parser.parse_args()


def configure_output_encoding() -> None:
    for stream in (sys.stdout, sys.stderr):
        if hasattr(stream, "reconfigure"):
            stream.reconfigure(encoding="utf-8", errors="replace")


def main() -> int:
    configure_output_encoding()
    args = parse_args()
    root = find_root(pathlib.Path.cwd().resolve())
    return Gate(root, args).run()


if __name__ == "__main__":
    sys.exit(main())
