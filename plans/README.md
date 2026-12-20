# SuperXray-gui 计划索引

日常使用、部署和接口说明见[文档索引](../docs/README.md)。本目录收录计划、决策和阶段验收记录。

| 要解决的问题 | 阅读入口 |
| --- | --- |
| 当前版本已实现什么，还有哪些准入门槛 | [项目状态](STATUS.md) |
| 本次维护审计的发现、修复顺序和功能候选 | [2026-12-10 维护审计](maintenance-audit-2026-12-10.md) |
| UI 与后端演进顺序 | [UI-first 路线图](01-strategy/ui-first-xray-stable-multi-core-roadmap.md) |
| 多内核设计提案 | [后端架构](02-architecture/backend-multi-core-architecture-plan.md)、[多内核 UI](03-ui-design/multi-core-ui-design-plan.md) |
| 协议与订阅 | [协议能力补齐](02-architecture/protocol-capability-completion-plan.md)、[WireGuard 服务端入口加固（第一阶段已实现，待外部验收）](02-architecture/wireguard-inbound-production-hardening-plan.md)、[Clash/Mihomo 策略设计及实现差异](02-architecture/clash-ai-anti-leak-engine-plan.md) |
| 文档最初的组织方案 | [文档体系规划](00-governance/documentation-system-plan.md) |

## 阶段记录

以下文件保存各阶段当时的交付范围、验证和回滚决策。现行入口与兼容要求以[项目状态](STATUS.md)为准。

| 阶段 | 记录 |
| --- | --- |
| 0 | [E2E 基线](04-ui-first-execution/phase-00-e2e-baseline.md)、[Xray 等价清单](04-ui-first-execution/phase-00-xray-parity-checklist.md) |
| 1–3 | [前端骨架](04-ui-first-execution/phase-01-frontend-shell.md)、[Go 静态接入](04-ui-first-execution/phase-02-go-static-integration.md)、[API SDK](04-ui-first-execution/phase-03-api-sdk-types.md) |
| 4–5 | [只读页面](04-ui-first-execution/phase-04-readonly-dashboard-logs-config.md)、[Xray 生命周期与配置](04-ui-first-execution/phase-05-xray-lifecycle-config.md) |
| 6 | [VMess/VLESS](04-ui-first-execution/phase-06a-inbounds-vmess-vless.md)、[Trojan/Shadowsocks](04-ui-first-execution/phase-06b-inbounds-trojan-shadowsocks.md)、[Hysteria2/WireGuard](04-ui-first-execution/phase-06c-06d-hysteria2-wireguard-stream.md)、[入站收尾](04-ui-first-execution/phase-06e-inbounds-wrap-up.md) |
| 7–9 | [设置、订阅、备份](04-ui-first-execution/phase-07a-settings-subscription-backup.md)、[默认入口灰度](04-ui-first-execution/phase-08-default-entry-gray-switch.md)、[安全收口](04-ui-first-execution/phase-09-security-closeout.md) |
| 10 | [准入及风险接受](04-ui-first-execution/phase-10-entry-gate-assessment.md)、[default-xray 只读 ADR](04-ui-first-execution/phase-10a-default-xray-readonly-adr.md)、[旧 HTML UI 退役决议](04-ui-first-execution/phase-10-legacy-ui-retirement-analysis.md) |
