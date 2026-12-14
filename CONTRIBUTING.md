# Contributing

Thank you for contributing to SuperXray. Keep changes focused, follow the nearest repository instructions, and use current source files as the authority.

## Setup

Requirements:

- Go `1.27.5` and a C toolchain for CGO/SQLite builds.
- Node.js 22.12 or newer and npm. The root and `frontend/` have separate lockfiles.

```powershell
if (-not (Test-Path -LiteralPath .env)) { Copy-Item .env.example .env }
go mod download

# Root Playwright/E2E dependencies
npm ci

# Vue frontend dependencies
Set-Location frontend
npm ci
Set-Location ..
```

The example `.env` uses Linux storage paths. For local development, set `XUI_DB_FOLDER`, `XUI_LOG_FOLDER`, and `XUI_BIN_FOLDER` to the intended directories before starting `go run ./main.go`. Use that same database directory when initializing a new account. Vite starts with `npm run dev` in `frontend/`. Login and API workflows use the Go-served panel. [Development guide](docs/development.md)

## Minimum verification

Run the smallest set that covers the changed area.

### Go/backend

`node_modules` can contain unrelated Go fixtures after `npm ci`. Build the package array from `go list` and filter those import paths before full tests.

```powershell
$goPackages = @(go list ./... | Where-Object { $_ -notmatch '/node_modules/' })
if ($LASTEXITCODE -ne 0 -or $goPackages.Count -eq 0) { throw 'go list failed or returned no project packages' }
go test $goPackages
go vet $goPackages
New-Item -ItemType Directory -Force bin | Out-Null
go build -o bin/SuperXray.exe ./main.go
```

### Vue frontend

```powershell
Set-Location frontend
npm run typecheck
npm run format
npm run lint
npm run test
npm run build
Set-Location ..
```

For browser workflows, install Chromium with `npx playwright install chromium` from the repository root. Set `SUPERXRAY_E2E_BASE_URL`, `SUPERXRAY_E2E_USERNAME`, and `SUPERXRAY_E2E_PASSWORD` for an isolated running panel, then run `npm run e2e`. Tests that require additional configuration or write access have their own gates.

### Shell and OpenRC

From the repository root on Linux or WSL, run the same full-severity scan and isolated regression suite used for the shell audit. The scan was verified with ShellCheck 0.9.0.

```bash
shellcheck --severity=style install.sh update.sh x-ui.sh DockerEntrypoint.sh DockerInit.sh scripts/gateway-egress-validate.sh tests/ops-scripts.sh x-ui.rc
bash tests/ops-scripts.sh
```

## Documentation and secrets

- Update README or `docs/` content when behavior, API names, parameters, configuration, or deployment steps change.
- Verify examples against `go.mod`, `frontend/package.json`, `.codex/project.toml`, and the current implementation.
- Keep credentials, private keys, tokens, cookies, live databases, subscription identifiers, and server audit artifacts out of commits.
- Run the repository secret scan before submitting changes:

```powershell
python scripts/secret_scan.py
```

## Change notes

Describe the problem, solution, impact, verification commands and results, risks, and rollback path. Avoid unrelated refactors, dependency upgrades, generated-file edits, or bulk formatting.
