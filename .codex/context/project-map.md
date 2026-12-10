# SuperXray-gui 项目地图

## 架构概览

SuperXray-gui 是基于 Go/Gin 的 Xray-core 管理面板。当前代码库处于“新 Vue 3 UI 默认入口 + 旧 HTML UI 已退役 + Phase 9 安全收口 + 风险接受的最小 Phase 10 Core API 入口”状态。

主进程启动管理面板，并根据 `subEnable` 设置决定是否监听订阅端口。

- Web Server：管理面板、新 Vue UI、REST API、WebSocket、设置、Xray 生命周期、后台任务。
- Sub Server：订阅服务，输出 URI/Base64、Xray JSON、Clash/Mihomo、WireGuard 配置和 diagnose 信息。

核心请求链路：

```text
Browser/API Client
  -> Gin middleware
  -> web/controller
  -> web/service
  -> database/model or xray API or core Manager
```

## 关键目录

| 路径 | 说明 | 主责代理 |
| --- | --- | --- |
| `main.go` | CLI、服务启动、信号处理、TG Bot 停止顺序 | `superxray-backend-service-guardian` |
| `config/` | 版本、应用名、路径和环境变量 | `superxray-backend-service-guardian` |
| `database/` | SQLite/GORM 初始化、模型、seeders | `superxray-database-steward` |
| `web/controller/` | Gin controller、API 路由、Core API | `superxray-go-integration` |
| `web/service/` | Inbound、Setting、Server、Xray、TgBot、Core、Geo、WARP/Nord | `superxray-backend-service-guardian` |
| `web/middleware/` | CSP、CSRF、Domain、Redirect 等中间件 | `superxray-security-gate` |
| `web/job/` | cron 任务：流量、IP、日志、LDAP、通知 | `superxray-backend-service-guardian` |
| `web/websocket/` | WebSocket hub 和广播通知 | `superxray-backend-service-guardian` |
| `frontend/` | Vue 3/Vite/TypeScript 新 UI 源码 | `superxray-frontend-migrator` |
| `web/ui` | Vite 构建输出，Go 嵌入资源 | `superxray-frontend-migrator` |
| `sub/` | 订阅服务器与协议输出 | `superxray-subscription-protocol-specialist` |
| `xray/` | Xray 进程、gRPC API、配置片段和 traffic | `superxray-backend-service-guardian` |
| `core/` | CoreManager、default-xray、experimental sing-box | `superxray-core-runtime-architect` |
| `tests/e2e/` | Playwright 阶段验收 | `superxray-e2e-gate` |
| `.github/`, `Dockerfile`, `install.sh` | CI/CD、容器、安装更新 | `superxray-devops-cicd-maintainer` |
| `docs/`, `plans/`, `README*.md` | 长期文档、阶段状态、用户说明 | `superxray-docs-i18n-maintainer` |
| `.codex/` | 项目级 AI 协作配置、技能和路由 | `superxray-ui-program-manager` |

## 核心依赖

后端核心依赖：

- `github.com/gin-gonic/gin`：Web/API 路由。
- `gorm.io/gorm` + `gorm.io/driver/sqlite`：SQLite 数据访问。
- `github.com/xtls/xray-core` + `google.golang.org/grpc`：Xray API 类型与 gRPC 集成。
- `github.com/robfig/cron/v3`：后台任务。
- `github.com/gorilla/websocket`：实时广播。
- `github.com/mymmrac/telego`、`github.com/go-ldap/ldap/v3`、`github.com/xlzd/gotp`：TG Bot、LDAP、TOTP。

前端核心依赖：

- `vue`、`vue-router`、`pinia`：SPA、路由和状态。
- `ant-design-vue`、`@ant-design/icons-vue`：组件和图标。
- `axios`：旧 API SDK。
- `vite`、`vue-tsc`、`eslint`、`node --test`：构建、类型、检查和单测。

## 当前业务主线

- Phase 0-8 已完成新 UI 壳、Go 静态接入、旧 API SDK、只读页面、Xray 生命周期、入站/客户端、设置/订阅/备份和默认入口灰度。
- Phase 9 聚焦安全收口：CSP/CSRF/XSS、下载鉴权、数据库导入安全、旧 API/数据模型兼容抽检。
- 2026-05-04 的[准入记录](../../plans/04-ui-first-execution/phase-10-entry-gate-assessment.md)记载当时本机隔离真实 Xray core 的 19 条 Playwright 验收通过。当前版本的通过、跳过和失败数应取自本轮测试报告。
- Phase 10 已风险接受并强制进入最小后端入口：CoreManager 注册表、`default-xray` 只读观察、`experimental-sing-box` 外部适配器。
- Phase 10 不放宽旧模型迁移、旧订阅语义、旧 Xray 生命周期和 legacy UI 回退边界。

## 数据契约

- 活跃入站模型仍是 `database/model.Inbound`。
- 客户端配置嵌入在 `Inbound.Settings` JSON 中，不是独立表。
- `StreamSettings`、`Sniffing`、`Settings` JSON 必须保持新 UI、旧 API、订阅服务和 Xray 配置生成可读。
- 订阅服务读取旧模型生成 URI/JSON/Clash/Mihomo/WireGuard 输出。
- `proxy_inbounds`、`proxy_clients`、`egress_*` 当前只能作为未来设计或文档概念，不是活跃写路径。

## 业务功能分区

- 面板与安全：登录、session、CSRF、CSP、设置、备份恢复、日志下载。
- Xray 运维：运行状态、启动/停止/重启、版本安装、配置模板、流量统计。
- 入站管理：VMess、VLESS、Trojan、Shadowsocks、Hysteria2、WireGuard、客户端管理、批量操作。
- 订阅输出：URI/Base64、Xray JSON、Clash/Mihomo、WireGuard、diagnose。
- Gateway Egress MVP：生成 Xray-compatible SOCKS5 inbound 与 Gateway CSV manifest。
- 多核心入口：只读 `default-xray` 和实验 `sing-box`，不替代 Xray 主路径。
- 发布部署：Linux 二进制、GHCR 镜像、install/update/x-ui 脚本、Docker。

## 运行态网络/代理排障要点

- 先区分任务域：发布/部署、服务器运行态、OpenWrt/Passwall 路由、客户端体验、文档复盘不能混为一个问题。
- 代理链路至少区分四类：显式 SOCKS、透明 REDIRECT、TPROXY、DNS 劫持。它们的“出口 IP”“命中方式”“验证命令”不同。
- 对网络与分流问题，优先读取：客户端出口行为 -> OpenWrt/中间设备 ACL 计数与运行缓存 -> 服务器进程/出口 -> 静态配置文件。
- 当 `ipify`、`uci`、`iptables -vnL`、`/tmp/etc/passwall/var`、`ps`、`iwinfo` 之间有冲突时，优先相信运行态计数和进程参数。
- “页面能打开”不等于“模型接口可用”；AI 平台需要单独验证主站、API、静态资源、控制台和 IDE 插件域名。

## 常用验证命令

```powershell
cd frontend
npm run typecheck
npm run lint
npm run test
npm run build
cd ..
npm run e2e
python scripts/secret_scan.py
python .codex/skills/superxray-release-cicd/scripts/release_gate.py --ci --metadata-only
```

Go 全量测试、vet 和 Windows 构建命令见 [CONTRIBUTING.md](../../CONTRIBUTING.md)。仓库安装前端依赖后，全量测试需过滤 `node_modules` 下的第三方 Go fixture。

## AI 配置上下文索引

- `.codex/context/dependency-map.md`：依赖树、技术栈、构建工具、验证入口。
- `.codex/context/business-flow-map.md`：核心业务链路到源码、代理、验证命令的映射。
- `.codex/context/codex-config-map.md`：`.codex` 文件职责、agent 契约字段、必跑验证。
- `.codex/context/conversation-retrospective-map.md`：近期对话暴露的典型陷阱、误判模式和修正策略。
- `.codex/context/runtime-network-debug-map.md`：客户端/中间设备/服务器三视角的网络排障证据地图。
- `.codex/workflows/config-validation-and-efficiency.md`：配置验证、技能验证、效率指标和迭代机制。
- `.codex/workflows/network-routing-debug-checklist.md`：网络/路由/代理问题的标准检查顺序与禁忌。
- `.codex/skills/superxray-server-deployment/SKILL.md`：服务器部署顺序、运行态证据、期限订阅和通用 SOCKS5 交付。
- `.codex/configuration-update.md`：方案 B 重构说明、应用指南和回滚方式。

## Codex 配置验证命令

```powershell
python .codex/skills/superxray-project-context/tests/test_validate_codex_config.py
python .codex/skills/superxray-project-context/scripts/validate_codex_config.py
python .codex/skills/superxray-project-context/scripts/validate_skill_formats.py .codex/skills/superxray-project-context .codex/skills/superxray-ui-first-migration .codex/skills/superxray-release-cicd .codex/skills/superxray-server-deployment
python .codex/skills/superxray-server-deployment/tests/test_validate_deployment_outputs.py
python scripts/secret_scan.py
```
