# 当前进度与事实审计

> 审计日期：2026-08-22。本文记录当前可核对结论，不重写历史快照；当前待办见 [开发计划](development-plan.md)。

## 审计结论

DeviceCopilot 的后端主闭环已完成，能够在 Go 控制面内执行能力范围解析、有界多轮状态、evidence packet、citation/适用范围复核、原子持久化、published release 绑定和结果反馈聚合。当前不应继续为了“架构完整”增加数据库、缓存、Team 或工具；下一轮价值主要在前端主旅程和少量强证据测试。

R10 v4 的结论仍是“质量通过、覆盖受限”：3 条 `supported` 是当前承诺域，47 条 `coverage_gap` 是应当 handoff 的产品边界。任何文档、页面或简历表述都不能把它改写为完整机型覆盖、生产准确率、真实维修成功率或 SLA。

## 当前可核对事实

| 范围 | 当前事实 | 证据入口 |
| --- | --- | --- |
| 在线 Agent | Go gate → Pi 单 Agent → `knowledge.read.v1` → Go validation；`needs_clarification`/`boundary` 零 Pi 调用 | [架构](architecture.md)、[Agent 设计](agent-design.md)、ADR 0011 |
| 能力发布 | release 绑定 manifest、case set、来源/审核/Embedding、runtime、模型/Prompt 和工具版本；漂移失败关闭 | [能力发布说明](capability-release.md)、ADR 0012 |
| 离线质量 | `portfolio-quality.v1` 有 8 条冻结旅程、180 次 Fixture 请求；当前 snapshot 为通过 | [R13 Fixture 证据](evaluations/r13-portfolio-quality-fixture-2026-08-21.md) |
| 用户结果 | 用户可对自己的诊断消息 upsert `resolved`/`still_investigating`/`needs_handoff`；管理员仅读取聚合 | ADR 0013、[API 契约](api-contract.md) |
| 工具链 | Node 26；`govulncheck v1.7.0` 必须显式安装，缺失时 `make check` 失败 | [运行手册](runbook.md) |
| 文档 | 当前状态、路线图、审计、架构取舍、历史索引和执行计划职责已拆分 | [开发计划](development-plan.md) |

## R13 定向验收（2026-08-21）

- Pi Runtime 的官方 SDK happy path fixture 从 1 秒增至 3 秒，R7 与 local lifecycle 跨进程 fixture 从 10 秒增至 20 秒；生产 RunBudget、local lifecycle 的 30 秒外层上限和短超时负向测试不变。受影响测试和整套 Pi 测试连续复跑均通过。
- Web 保留 Vitest 默认的 5 秒单测超时，但关闭跨文件并行，避免受限本机上多个 Ant Design/jsdom worker 争抢 CPU；完整套件为 13 个文件、43 个测试通过。这只改变测试执行拓扑，不改变页面或 API 行为。
- `make portfolio-quality` 生成 `passed` 的脱敏报告，并在运行前验证 published runtime release、manifest、release case set 和迁移快照。报告包含 release/tool/migration/report hash；通过 `go run` 生成时 VCS build metadata 缺失会如实显示 `vcs_state=unknown`，不会伪称工作树干净。
- 管理员质量概览只增加 `releaseId`、`toolRegistryVersion` 与 `reportHash`。报告原文、问题、Prompt、完整回答、引用正文、actor、设备、会话和本地路径不进入 HTTP API；前端以可展开的“可复现性边界”显示截断指纹。

最终验收已执行：`make install-govulncheck` 固定到 `v1.7.0`，`make portfolio-quality` 通过（8 条旅程、180 次请求），`make release-scan` 通过，`make check` 通过，`git diff --check` 通过；17 份现行 Markdown 文档的本地链接及大小写审计通过。

2026-08-22 的合并前隐私审计清除了示例连接串中的本机用户名，移出了工具缓存、Playwright/Ruff/Pytest 缓存、运行时日志/二进制和 MinIO 客户端配置；`data/local/minio` 业务对象与历史评测生成物按约束保留在本机且不进入 Git。

## 仍需如实保留的限制

- Fixture 只证明冻结控制面行为。真实模型抽样必须通过外发治理、凭据和环境门；未运行时是 `not_run`，不是成功。
- 用户反馈是观察性信号，样本不足时必须明确标注，且不自动训练、入库、改 manifest 或发布能力。
- Web 构建仍有 544.84 kB 入口 chunk 的 Vite 提示，`npm ci` 仍报告 3 个 high severity audit 项；两项都进入下一轮 P1 的回归验证范围，当前未执行未经验证的依赖升级或分包重构。
- 浏览器端到端覆盖、多实例运行、备份恢复和真实设备集成未构成当前简历项目的完成声明。
- Team、覆盖扩展和生产化只在 [开发计划](development-plan.md) 的条件满足后立项。

## 可以与不可以宣称

可以说：项目实现了可审计的能力范围门、证据包、受限单 Agent、冻结评测、控制面性能观察、用户结果反馈和管理员脱敏聚合。

不可以说：项目已经覆盖所有 3D 打印机、模型在生产环境达到某个准确率/SLA、Fixture 等于真实模型表现、用户反馈已经自动改进知识，或多 Agent 已经带来可证实收益。
