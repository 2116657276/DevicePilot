# R12 标杆能力质量与结果闭环设计

## 目标

不扩大 R10 v4 的 3 条 `supported` 和 47 条 `coverage_gap`，围绕 Voron V2.4 运动校准建立可演示、可审计、可量化的 Agentic RAG 产品闭环。

## 架构

```text
published capability + evidence policy
  → frozen diagnostic journeys
  → redacted portfolio-quality.v1 report
  → admin quality overview
  → user outcome feedback
  → admin aggregate outcome view
```

Go 是唯一业务写入者；Pi 是单 Agent，只能调用登记的 `knowledge.read.v1`；Python 只负责解析、Embedding 和离线评测；不新增 Redis、Qdrant、图编排或真实设备控制。

## P0：质量基线与可复现工具链

统一 `.nvmrc`、前端 package/lockfile、Pi Runtime package/lockfile、Makefile 和 CI 到 Node 26。`govulncheck` 固定为 `v1.7.0`，二进制安装在忽略的 `bin/`，`make check` 缺失时失败并提示 `make install-govulncheck`。

`portfolio-quality.v1` 冻结 8 条旅程：Voron 校准直达、缺固件澄清、同会话补答、越界校准、证据绑定失败、Voron 配置、Prusa Buddy 错误码和未知型号边界。Fixture 运行每条旅程 20 次，报告能力决策、多轮闭环、证据绑定、handoff、边界零 Agent 调用、P50/P95、工具数、Token、成本和完整 provenance。

管理员质量概览加入 `portfolio` 静态摘要；质量报告缺失、无法解析或 provenance 不完整时显示 `unavailable`，不显示半可信结果。

## P1：Voron 标杆体验

不修改 Voron manifest、来源或能力状态。结果卡将 Go 已验证的能力、已确认事实、待补信息、证据状态和最终动作组织为四步“校准决策轨迹”，不展示思维链。

`make portfolio-quality-real` 只在显式开启、凭据存在且 `knowledge-egress.v1` 允许时运行 5 次支持路径与澄清/边界控制样本。真实结果只作观察记录，缺少条件时为 `not_run`。

## P2：结果反馈和管理员洞察

新增 `diagnostic_outcomes` 表，按 `diagnostic_message_id` 唯一保存当前反馈，绑定结果哈希、manifest、能力/证据状态、三态 outcome、actor 和时间。用户可通过 `PUT /v1/diagnostic-messages/{messageId}/outcome` 更新自己的结果；管理员通过 `GET /v1/quality/diagnostic-outcomes` 读取聚合计数。

`DiagnosticResult` 增加 Go 填充的 `messageId`，历史消息携带反馈摘要以便刷新恢复。Prometheus 不增加动态能力或用户标签；反馈只进入 PostgreSQL 聚合读模型。

## 验收

最小测试覆盖一条全量冻结旅程、质量报告脱敏解析、Voron 决策轨迹、反馈所有权/更新和管理员隔离。终验执行 `make install-govulncheck`、`make check`、`make portfolio-quality`、OpenAPI 生成/校验和 `make release-scan`；真实质量命令不纳入普通门禁。
