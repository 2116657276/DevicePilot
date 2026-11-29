# 当前开发计划

> 状态：R11、R12 和 R13 P0—P2 已完成；下一主线是前端可用性与少量高价值验证，而不是继续扩张后端或知识覆盖。
> 更新时间：2026-08-22。历史任务的当时事实保留在 ADR、日期化设计和实施计划中，本页只维护当前优先级。

## 先看什么

| 问题 | 权威入口 |
| --- | --- |
| 当前要做什么、为什么先做 | 本文 |
| 产品里程碑和已完成范围 | [路线图](roadmap.md) |
| 已验证事实与尚未证明的结论 | [进度审计](progress-audit.md) |
| 架构边界与职责 | [系统架构](architecture.md)、[ADR 0011](adr/0011-capability-aware-evidence-first-agentic-rag.md)、[ADR 0013](adr/0013-portfolio-quality-and-outcome-loop.md) |
| 日常命令、资料和外发治理 | [运行手册](runbook.md)、[评测规范](evaluation.md)、[资料溯源](provenance.md) |
| 历史计划、报告和验收 | [历史索引](next-phase.md) |

## 当前基线

后端主闭环已经具备：Go 是唯一业务写入者；它在调用 Pi 前解析已发布 capability、维护有限会话状态并生成 evidence packet；Pi 是唯一在线、只读 `knowledge.read.v1` 的单 Agent；Go 在持久化前复核 citation、范围、风险、权限、审计和幂等。`needs_clarification` 与 `boundary` 不调用 Pi。用户结果反馈以三态 upsert 写入 `diagnostic_outcomes`，管理员只能读取低基数聚合。

R10 v4 的可承诺范围没有变化：3 条 `supported` 是承诺域，47 条 `coverage_gap` 是明确边界，不可用“配置”“校准”等宽泛词绕过 handoff。R12 的 `portfolio-quality.v1` 是 8 条冻结旅程、每条 20 次的本机 Fixture 控制面评测；它能证明固定输入下的路由、会话、证据与降级行为，不代表生产准确率、真实维修成功率或 SLA。最新可提交的脱敏快照见 [R13 Fixture 证据](evaluations/r13-portfolio-quality-fixture-2026-08-21.md)。

R13 已补齐三个容易被忽略的可信性缺口：Pi 测试 fixture 的并行时序稳定性、质量报告对已发布 release/迁移/工具版本的绑定，以及管理员页的脱敏可复现性披露。它没有新增资料、机型、数据库表、Agent 工具或 Team 路由。

## 优先级规则

1. 先改善真实演示者看得到、能完成的主路径，再增加新的能力或框架。
2. 先补能推翻核心 claim 的少量行为测试，再增加快照测试和指标图表。
3. 新的知识覆盖必须由明确需求驱动；每个切片单独经历“来源审核 → capability/case → 冻结评测 → 人工发布”。47 条边界不以清零为目标。
4. Team、图编排、Redis、Qdrant、真实设备控制和自动知识回写均不是默认待办；它们需要独立 ADR 和可重复收益证据。

## 已完成阶段

| 阶段 | 状态 | 已交付结果 | 关键验证 |
| --- | --- | --- | --- |
| R11 / R11-A | 完成 | claim 级能力门、全量边界 handoff、有限会话状态、evidence packet、发布工件失败关闭 | `make check-capabilities`、`make check-capability-release` |
| R12 P0—P2 | 完成 | Node 26 / 固定 `govulncheck v1.7.0`、8 条冻结旅程、Voron 决策轨迹、可选真实抽样门、三态用户反馈与管理员聚合 | `make portfolio-quality`、OpenAPI/前后端定向测试 |
| R13 P0—P2 | 完成 | 文档真相层、质量报告 release/provenance/hash、管理员脱敏可复现性摘要、稳定 Pi/Web 测试基线 | `make portfolio-quality`、`make check-openapi`、Pi/Go/Web 定向测试与 `make check` |

## 下一轮：前端和验证主线

### P0：把标杆诊断旅程变成顺畅的演示体验

**目的：** 让首次使用者能在不理解内部术语的情况下完成“选择设备 → 发起诊断 → 补答 → 看懂证据与下一步 → 提交结果反馈”的闭环。

**范围：** 只改 React、公开 API 消费层和必要的展示文案；不改 capability、资料和 Go 业务决策。优先处理加载、空态、失败重试、反馈已保存状态、移动端信息密度和键盘可达性。Voron 运动校准仍是唯一重点演示切片。

**最小任务：**

- 审查诊断工作台各状态，补齐首次进入、无可用设备、缺固件、多轮补答、boundary handoff、反馈已保存/失败重试的明确反馈。
- 将“范围匹配 → 上下文确认 → 证据绑定 → 受控下一步/人工接管”决策轨迹保持为可扫描组件，不展示模型思维链。
- 让质量控制台明确区分 Fixture、真实抽样 `not_run` 与用户观察数据；保留“非 SLA”提示和可展开的 provenance。
- 为上述高频路径各保留一条交互测试；不扩张大规模视觉快照。

**进入条件：** 当前 `make check` 通过，且不修改 R10/R12 发布工件。
**退出条件：** desktop 与窄屏都没有阻塞操作的空白状态；键盘可到达核心按钮与 `<details>`；关键状态有对应的错误恢复提示。
**验证：** `cd apps/web && npm test -- DiagnosticWorkspace.test.tsx ResultCard.test.tsx OperationsPage.test.tsx && npm run typecheck && npm run build`。

### P1：把“可验证”变成可重复展示

**目的：** 为简历和面试提供一条可一键复现、不过度宣称的证据路线。

**范围：** 补强 mock browser flow、契约检查、报告快照说明和页面中的性能/成本标签；不把 Fixture 成绩包装成真实模型 KPI。

**最小任务：**

- 为 Voron 标杆旅程增加一条 mock 浏览器端到端流：发起、补答、查看决策轨迹、提交反馈、管理员读取聚合。
- 将 API/OpenAPI 生成、质量报告解析和前端 consumer 纳入一次明确的契约回归，防止字段悄然漂移。
- 记录本机控制面 P50/P95、平均工具数、Token 与估算成本的来源与运行条件；只在同一冻结数据集、release 和机器条件下比较。
- 评估主 bundle 与依赖审计，但只在能验证不破坏当前构建/交互时升级依赖或做分包。

**进入条件：** P0 的核心旅程可用，mock 数据不得含真实用户、资料正文或密钥。
**退出条件：** 一条浏览器 flow 和一条报告→API→页面 flow 可重复通过；性能数字均有数据集/release/运行条件。
**验证：** `make portfolio-quality && make check-openapi && make web-e2e-mock && make release-scan`。

### P2：用观察性反馈指导产品，而不是自动学习

**目的：** 让三态结果反馈开始形成可解释的产品信号，并验证管理台面对零样本和少量样本时不会得出错误结论。

**范围：** 反馈展示、管理员聚合筛选/阅读体验、脱敏导出说明和少量授权/幂等回归。反馈不进入知识库、来源 registry、评测集、manifest 或发布包。

**最小任务：**

- 在管理员面板按 capability/release 阅读 resolved、still_investigating、needs_handoff 的计数，同时始终标注样本不足时的“观察数据”。
- 增加一条管理员隔离和一条反馈更正（upsert）行为测试；不产生高基数 Prometheus 标签。
- 基于真实或演示反馈提出人工 review 候选清单；候选与正式能力发布严格分离。

**进入条件：** P1 的端到端展示已稳定，隐私与对象所有权测试仍通过。
**退出条件：** 管理员可以读懂聚合口径而不会看到 actor、设备、问题、回答或引用正文；没有“反馈自动改变知识”的隐性路径。
**验证：** `go test ./internal/application ./internal/adapters/http -run 'Outcome|Quality' -count=1 && cd apps/web && npm test -- OperationsPage.test.tsx`。

## 条件性阶段：只有证据满足时才立项

### P3：按需扩大一个能力切片

触发条件是明确的用户/产品需求，而不是为了提高“覆盖率”。每个候选必须有固定来源、版本、许可证、哈希、品牌/型号/固件适用范围、直接证据和独立冻结 case；通过人工审核与 published release 后才可进入承诺域。否则保留 `coverage_gap + handoff`。

### P4：单 Agent 对照实验后再决定 Team

只有冻结复杂集显示单 Agent 对查询分解、跨来源冲突或证据充分性存在可重复缺口，才研究 `manual_researcher || case_researcher → deterministic merge → safety review`。上线前必须同时满足：复杂题完整证据覆盖率至少提升 10 个百分点、简单题不必要升级率不超过 20%、全部安全硬门禁零失败，并由独立 ADR 记录。当前不把 Team 写成已实现能力。

### P5：生产化（当前不排期）

真实多实例运行、外部身份、备份/恢复、运行告警、负载/容量、依赖漏洞处置、灾难恢复和真实设备集成需要新的产品授权与 ADR。它们超出简历项目的当前目标，不能借“后端已完成”而默认开始。

## 每轮的完成清单

在宣布任一阶段完成前，至少运行与改动相称的定向测试；跨契约或后端变更还应运行：

```bash
make install-govulncheck
make portfolio-quality
make release-scan
make check
git diff --check
```

真实模型抽样始终是显式可选步骤：`make portfolio-quality-real` 只有在外发治理、凭据和环境同时满足时执行。输出为 `passed`、`failed` 或 `not_run`；`not_run` 不是通过，也不是失败，更不能被改写为生产结论。
