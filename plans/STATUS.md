# SuperXray-gui 项目状态

2026-12-10 按仓库版本 3.7.8 核对。版本号来自 [config/version](../config/version)。本页记录可从源码确认的实现与已批准的阶段门槛。服务运行状况及本次验证结果见[维护审计](maintenance-audit-2026-12-10.md)。

## 当前实现

| 范围 | 实现及依据 |
| --- | --- |
| 管理界面（Phase 0–8） | Vue 3、Vite、TypeScript 源码位于 `frontend/src`，构建到 `web/ui` 由 Go 嵌入。面板入口为 `<webBasePath>panel/`，兼容入口为 `<webBasePath>panel/ui/`。当前包含登录、仪表盘、日志、Xray、内核实例、入站、客户端、设置及 API 文档页面。[服务端入口](../web/ui.go)、[客户端路由](../frontend/src/router/index.ts) |
| 兼容边界 | 2026-06-11 退役旧 HTML UI。兼容性通过旧 API、`database/model.Inbound` 的 JSON 字段、订阅输出和 Xray 配置验证。客户端及 WireGuard peer 的开关操作已有浏览器用例。[退役决议](04-ui-first-execution/phase-10-legacy-ui-retirement-analysis.md)、[客户端验收](../tests/e2e/client-toggle.spec.ts) |
| 安全与运维（Phase 9） | 面板已有会话、CSRF、CSP、备份和恢复保护。公开 v1 保留 live/ready 快照与请求指标，新增 dependencies 探针分别报告数据库、Xray 和订阅监听，依赖异常返回 503。Xray 管理页已区分草稿、保存与应用。[API 契约](../docs/openapi/api-v1.yaml)、[运维验收](../docs/operations-readiness.md) |
| 订阅 | URI/Base64、Xray JSON、Clash/Mihomo 和 WireGuard 导出沿用现有入站模型。Clash 的标题、路由、完整模板和 AI 策略等设置由请求快照按设置修订号刷新。监听地址和已注册路由仍在服务启动时确定。[订阅服务器](../sub/sub.go)、[请求控制器](../sub/subController.go)、[协议覆盖测试](../sub/protocol_capability_test.go) |
| 多内核（Phase 10 限定准入） | 内核 API 注册实例列表、状态与 validate/start/stop/restart 操作。`default-xray` 只读，其生命周期仍由原 Xray 服务管理。`experimental-sing-box` 是单独注册的外部进程适配器，运行依赖可用二进制和配置。[路由](../web/controller/core.go)、[适配器注册](../web/service/core_service.go)、[sing-box 实现](../core/singbox/adapter.go) |
| Gateway Egress MVP | 前端生成 Xray 入站配置和 Gateway CSV 登记清单。自动登记、`egress_*` 持久化与出口治理 API 仍属设计范围。[配置生成](../frontend/src/utils/gatewayEgressMvp.ts)、[交接与门槛](../docs/SUPERXRAY_GUI_VPN_LAYER_HANDOFF_CN.md) |

## 历史验收和后续门槛

- 2026-12-10 在临时 SQLite 库、回环监听及 Windows amd64 Xray 26.10.10 下，当前工作树的 28 项 Chromium 验收全部通过，包含配置状态、跨页草稿保护、核心重启、备份回灌及订阅抽查。路由编辑器的标签提交另经 8 次重复验证。[验收范围与结果](maintenance-audit-2026-12-10.md)

- 2026-05-04 的记录报告隔离真实 Xray 环境下 19 条 E2E 通过。同次记录接受有限的 Phase 10 准入风险，要求在 CI 或第二个隔离环境复刻完整的非跳过验收。该记录的结果仅对应当时版本。[准入记录](04-ui-first-execution/phase-10-entry-gate-assessment.md)
- 3.7.3 集成记录另报告本地面板配合 Xray 26.10.21 实跑 21 条 E2E，全部通过，零跳过、零重试波动，包含重启与数据库导入。3.7.8 的第二环境验收仍需本版本的独立运行记录。[3.7.3 集成验收](../docs/upstream-v3.7.3-integration.md)
- 2026-11-21 的上游同步评估在临时数据库、独立端口和官方 Windows 核心下通过 24 项 Chromium 测试，覆盖流量单条重置、登录、核心重启和数据库导入。结果对应当次工作区及环境。[11 月 21 日回归记录](../docs/upstream-sync-assessment-2026-11-21.md)
- 当前 E2E 应通过本版测试入口运行，记录实际通过、跳过和失败数。另记录测试版本、环境、重启、写入、回灌导入和订阅抽检开关，以便解释跳过项。[验证说明](../CONTRIBUTING.md)、[面板验收](../tests/e2e/legacy-panel.spec.ts)
- 接管 Xray 生命周期前需要旧 API 行为对照及 Phase 10.2 评审。新入站或客户端写模型、动态能力表单和生产默认内核的变更仍需独立阶段决策。[只读实例 ADR](04-ui-first-execution/phase-10a-default-xray-readonly-adr.md)、[阶段门槛](../.codex/skills/superxray-ui-first-migration/references/phase-gates.md)

迁移前设计、各阶段实施与回滚记录见[计划索引](README.md)。
