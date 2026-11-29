# 简历项目审核与交付口径

> 当前工程评审（2026-08-12）已单独记录在 [`engineering-review-2026-08-12.md`](engineering-review-2026-08-12.md)，包括架构总结、P1–P3 问题、面试追问、验证基线和分批改进计划。本页原有内容保留为较早的交付口径和历史证据；代码改进期间以新评审为当前入口。

审核日期：2026-08-10。

本文记录对当前代码、迁移、评测报告和演示资料的交叉审核结果。它用于决定项目如何作为简历项目展示，不改变历史验收快照，也不把未来路线描述成当前能力。

## 一句话定位

当前项目最准确的定位是：

> 面向开放桌面 3D 打印设备的可审计售后智能诊断与工单协作后端。

R10 当前补充了多品牌开源固件范围：v1 冻结分母为 32 个 active revision、564 个 chunk/embedding、12 个 active 型号；最新 v4 报告为 3 条 supported、47 条 coverage gap，supported Recall@10=1、gap 零命中、负向门禁失败为 0、citation 4/4 可访问、1000 次/固件切片性能批次失败 0，整体为质量通过但覆盖受限，不能写成诊断准确率。v3 的 18/32 是独立历史快照。Sovol 独立验收通过；RRF 三份固定资料均按 `reprap_firmware` 生态层独立 active，保持本地-only，两个旧 HTML quarantine 记录保留，且不进入该分母。严格 DeepSeek 固定质量场景已 4/4 通过，但不等同于生产质量指标。

当前 active 资料切片已覆盖 `Creality / Ender-3 V2`、`Creality / CR-10`、`Creality / Ender-3 S1`、`Elegoo / Neptune`、Prusa Buddy、Sovol SV06/SV06 Plus 和 Voron V2.4。Ender-3 V2 为 `full` 演示主切片，其余为 `limited` 配置/固件生态参考；Prusa Buddy 为独立有限覆盖。Marlin 和 Klipper 是固件生态，不是硬件品牌；不能把 limited 配置参考写成厂商认证或完整售后覆盖。

不应将项目描述为覆盖家电、工业设备或所有 3D 打印机的通用售后平台，也不应声称系统能控制打印机、执行 G-code、自动维修或达到生产 SLA。

说明：上方范围描述保留 R7 对照；当前 R10 已把 Prusa Buddy 作为独立有限覆盖 active 语料，并新增 Sovol SV06/SV06 Plus、Voron V2.4。Sovol PDF 已通过可写 Docling 缓存下的独立验收；RRF 三份固定资料可作生态层证据，但不绑定品牌型号、不允许外发，旧 HTML quarantine 仅作治理历史证据。

## 当前可证明的成果

| 能力 | 当前事实 | 证据边界 |
| --- | --- | --- |
| Go 业务控制面 | 身份、会话、设备、诊断、工单状态机、幂等、审计和统一错误已实现 | 单机模块化单体，未证明生产并发 |
| 知识摄取 | 来源 manifest、许可证、revision、SHA-256、MinIO、River、Docling、BGE-M3 和索引状态已实现 | R1 真实纵向 fixture 是 Markdown；PDF/DOCX 仍需更多真实样本 |
| 混合检索 | PostgreSQL `tsvector` + pgvector + RRF、型号/版本/可见性过滤和引用校验已实现 | R7 已完成四个 active 型号的 60 条 bound 安全评测；历史 R2 指标仍只代表 Ender-3 V2 |
| Agent | PydanticAI、DeepSeek 窄适配器、七个只读工具、型号解析、结构化结果、预算和安全转人工已实现 | 确定性多型号门禁和最新严格 DeepSeek 4 条固定场景已通过；仍不能把固定样本外推为生产质量指标 |
| MCP | Go 提供 `knowledge.read.v1` 七个只读工具，Python 使用窄型 Client | 不提供 Work Order MCP，不允许 Agent 写入正式工单 |
| 工单 | 草稿、一次性确认 token、草稿哈希、幂等、状态机、事件、审计、工程师分派、评论/内部备注、维修结果和最小客服队列已实现 | 高并发运营队列、附件和工单 WebSocket 仍未实现 |
| 本机工作台 | React 诊断工作台覆盖设备、诊断、引用、工单和协作；管理员质量与资料控制台展示脱敏快照并复用既有资料操作 | 本机单实例交付；不承诺生产级权限运营、实时协同或外部质量评测自动化 |
| 可靠性 | 30 条确定性 Agent 场景、11 项故障矩阵、PostgreSQL 回滚、SSE 断线恢复和 R7 多品牌安全门禁已有报告 | 确定性替身不等于真实模型质量或多进程生产演练 |
| 可观测性 | `healthz`、`readyz`、`metrics`、结构化日志、`X-Trace-Id`、HTTP/登录指标已实现 | OpenTelemetry、Agent/工具/检索细粒度指标尚未接入 |

当前 R10 v1 评测范围为 32 个 active revision、564 个 chunk、564 个 embedding；最新 v4 报告为 `eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json`，3 条 supported 的 Recall@10 为 1.0，47 条 coverage gap 零命中并 handoff。v3 的 18/32 仅作历史对照。历史 R2 指标仍只代表 Ender-3 V2；所有指标都不能写成真实维修准确率。

## 与最初构想的对照

| 初始构想 | 当前状态 | 结论 |
| --- | --- | --- |
| 账号、角色、设备登记 | 已实现 | 后端闭环可展示 |
| 设备资料登记、版本化摄取和 RAG | 已实现首版 | 已有 Creality/Elegoo 多型号 active 资料，但 limited 切片不是完整厂商售后覆盖 |
| 带来源的诊断建议 | 已实现 | Agent 默认关闭；启用后仍必须经过 Go 引用复核 |
| 工单草稿与人工确认 | 已实现 | 正式工单只有 Go 确认接口可以创建 |
| 工单状态机和审计 | 已实现 | 分派、评论/内部备注和维修结果实体已在 R8.1 落地 |
| 客服接管和多角色协作 | R8.1 最小闭环已实现，并补充工作人员队列视图 | 已有分派、评论/内部备注、维修结果、状态/优先级/负责人筛选和游标分页；高并发队列运营能力仍未实现 |
| 工单实时推送 | 部分实现 | 诊断 SSE 和历史补偿已实现，工单 WebSocket 仍未启用 |
| 自动化检索、Agent 和故障评测 | 已实现门禁 | 30 条 Agent 集使用固定模型和假工具；R6.0 另有 3 条真实 DeepSeek 观察样本，不代表真实模型质量 |
| React 工作台 | 已重构为诊断工作台与管理员质量/资料控制台 | 只消费 OpenAPI/SSE 和脱敏质量摘要；不含工单 WebSocket、附件或浏览器侧外发审批 |
| 第二品牌/产品切片 | 首批资料已激活并完成 R7/R10 隔离评测 | Elegoo Neptune、Prusa Buddy、Sovol 和 Voron 均为有限覆盖；不能描述为厂商认证或完整售后资料 |
| 图片 OCR/分析 | 未实现 | 仅保留授权和安全边界 |
| 本机原生交付 | R9 已完成 | 使用统一脚本启动服务并生成数据/性能/门禁报告；不引入 Docker。基线报告位于 `eval/reports/generated/r9-local/20260806-local-baseline/` |

按原始“完整售后协作平台”理解，项目尚未完成；按“可审计的 AI 后端控制面”理解，R0—R5.4 已完成，下一核心价值是可复现演示而不是继续增加 Agent 框架。

## 交付前优先级

当前资料已经足够支撑简历项目，优先级应从“增加资料”切换为“增加可验证证据”。完整执行清单见 [`current-priorities.md`](current-priorities.md)。

### P0：多品牌检索硬门禁

把 60 条多品牌场景绑定到当前 active revision/chunk，重新计算 Recall@5/10、MRR、nDCG、型号过滤和 handoff 指标，并确保跨品牌错误引用、型号错配、未知型号强行诊断和虚假引用均为 0。历史 R2 报告保持快照，不修改或冒充 R7 指标。

### P1：Agent 与本机工作台

前端现已完成诊断工作台与管理员质量/资料控制台的本机重构：角色导航、URL 工作上下文、资料治理操作、质量快照、证据呈现和协作处理均只通过既有 OpenAPI/SSE。Agent 仍只允许使用现有 PydanticAI/MCP 与固定场景；严格真实 DeepSeek 固定样例已通过，新增资料仍必须经过管理员外发治理，不能因前端存在而扩大资料范围。

### P2：售后协作能力

R8.1 已补齐工程师分派、评论/内部备注、维修结果和角色权限；下一步只验证事件表、SSE/轮询的断线补偿和协作视图刷新。这部分比继续增加只读工具更能体现售后 Agent 的业务价值，WebSocket 仍后置。

### P3：交付和发布

完成本机一键启动、模型离线加载、健康检查、迁移/bucket 初始化、演示脚本、性能基准和许可证扫描。原始资料、模型、密钥和私有报告不进入公开交付物。

### P4：岗位适配扩展

R9 稳定后只选择一个方向：增加公开资料充分的家电型号族，或增加授权图片 OCR。更推荐先做家电型号族，以证明设备知识建模可以迁移到海尔场景；不要同时启动两个扩展。

## 简历表述边界

可以准确描述：

- Go + PostgreSQL/pgvector + MinIO + River 的事务化知识摄取和混合检索；
- PydanticAI + MCP 的只读 Agent，以及 Go 侧权限、引用、审批、幂等和审计边界；
- 60 条检索基线、30 条确定性 Agent 安全场景、11 项故障矩阵和 Go race/Python 测试；
- 一次受保护的 Go → MCP → PostgreSQL/pgvector → BGE-M3 → DeepSeek 联调 smoke。

不能描述：

- 已完成通用家电/工业设备售后平台；
- 已完成生产级前端协作、工单 WebSocket、Docker Compose 或图片诊断；
- 30 条确定性评测代表真实模型质量；
- 真实维修准确率、企业用户量、生产并发、线上 SLA 或自动设备控制。

## 证据入口

- 当前路线与阶段门禁：[`roadmap.md`](roadmap.md)
- 当前优先级和完成标准：[`current-priorities.md`](current-priorities.md)
- 当前事实与运行记录：[`progress-audit.md`](progress-audit.md)
- 演示边界：[`demo.md`](demo.md)
- 检索/Agent/故障评测：[`evaluation.md`](evaluation.md)、[`r5-agent-evaluation.md`](r5-agent-evaluation.md)、[`failure-matrix.md`](failure-matrix.md)
- 数据和许可：[`data-sources.md`](data-sources.md)、[`provenance.md`](provenance.md)、[`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)
