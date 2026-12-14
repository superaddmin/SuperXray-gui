# SuperXray-gui 验证矩阵

按变更影响面选择最小相关命令；发布前再扩大到全量。

| 变更类型 | 最小验证 | 扩展验证 |
| --- | --- | --- |
| Go controller/service/job | `go test ./web/service ./web/controller ./web/job` | `go test ./...`, `go vet ./...` |
| 数据库模型/迁移/导入 | `go test ./database ./database/model` | `go test ./...`, 备份/导入隔离验证 |
| Xray 进程/API | `go test ./xray ./web/service` | 真实 Xray core 隔离 E2E |
| CoreManager/sing-box | `go test ./core/... ./web/service ./web/controller` | 禁止写路径搜索、CoreInstances E2E |
| 订阅输出 | `go test ./sub ./web/service` | 订阅 URL/JSON/Clash/Mihomo/WireGuard 矩阵抽检 |
| Gateway Egress MVP | `cd frontend; npm run test` | Xray config 与 CSV manifest 手工/浏览器抽检 |
| Vue 新 UI | `cd frontend; npm run typecheck`, `cd frontend; npm run lint` | `cd frontend; npm run test`, `cd frontend; npm run build`, E2E |
| `web/ui` 构建产物 | `cd frontend; npm run build` | `go build -o bin/SuperXray.exe ./main.go`, 浏览器冒烟 |
| 新 UI Go embed / 旧 UI 退役 | `go test ./web`, `go build -o bin/SuperXray.exe ./main.go` | 浏览器检查 `/panel/`, `/panel/ui/`，并确认 `/panel/legacy*` 不再注册 |
| 安全中间件/下载/导入 | `go test ./web/middleware ./web/controller ./web/service` | XSS/CSRF 搜索、E2E 安全路径 |
| Playwright 旅程 | `npm run e2e` | headed/UI 模式、截图/trace 分析 |
| Docker/CI/脚本 | release gate metadata check | Docker build、CI dry-run、shellcheck 如可用 |
| 服务器部署/订阅交付 | `python .codex/skills/superxray-server-deployment/tests/test_validate_deployment_outputs.py`, `validate_codex_config.py`, `secret_scan.py` | 服务器 `systemctl`/`ss`/`journalctl`、公网订阅 GET+diagnose、SOCKS5 出口探测 |
| 在役 systemd 升级 | [隔离演练](../../docs/systemd-upgrade.md#隔离演练与交接)覆盖 SSH 断连、迁移失败、超时回滚和正常确认 | 停服前核实本地作业、独立 timer 与外部基线。按[外部验收](../../docs/operations-readiness.md#升级期间的外部验收)确认并检查原截止时间后的服务状态 |
| 发布 | `release_gate.py --install-tools` | Go 全量、frontend 全量、E2E、CodeQL/CI |
| 文档/i18n | `python scripts/secret_scan.py`、文档链接和 key 对齐检查 | frontend i18n tests、release metadata check |
| Codex 治理配置 | `python .codex/skills/superxray-project-context/tests/test_validate_codex_config.py`, `python .codex/skills/superxray-project-context/scripts/validate_codex_config.py`, portable skill validate wrapper | `python scripts/secret_scan.py`, release metadata check、相关 agent workflow 演练 |

## 常用搜索

```powershell
rg "v-html|innerHTML|insertAdjacentHTML" frontend/src web/ui sub -n
rg "unsafe-inline|unsafe-eval" frontend/src web/ui -n
rg "proxy_inbounds|proxy_clients" core web/controller web/middleware web/service database/model frontend/src web/ui -n
rg "egress_|Gateway Egress|gatewayEgressMvp" frontend/src docs plans -n
python scripts/secret_scan.py
```

## E2E 环境变量

```powershell
$env:SUPERXRAY_E2E_BASE_URL = "http://127.0.0.1:<port>/<webBasePath>/"
$env:SUPERXRAY_E2E_USERNAME = "<username>"
$env:SUPERXRAY_E2E_PASSWORD = "<password>"
$env:SUPERXRAY_E2E_RESTART = "1"
$env:SUPERXRAY_E2E_MUTATION = "1"
$env:SUPERXRAY_E2E_IMPORT_DB = "1"
$env:SUPERXRAY_E2E_SUB_URL = "<redacted-subscription-url>"
```

测试从 `webBasePath` 拼接 `panel/...` 页面和 API 路径。真实凭证和订阅 URL 通过隔离环境注入，交接记录只保留占位符。

## 结果记录

交付说明必须写明：

- 已运行命令。
- 通过/失败结果。
- 未运行原因。
- 失败时的首个错误和下一步动作。

## Codex 配置验证

```powershell
python .codex/skills/superxray-project-context/tests/test_validate_codex_config.py
python .codex/skills/superxray-project-context/scripts/validate_codex_config.py
python .codex/skills/superxray-project-context/scripts/validate_skill_formats.py .codex/skills/superxray-project-context .codex/skills/superxray-ui-first-migration .codex/skills/superxray-release-cicd .codex/skills/superxray-server-deployment
```
