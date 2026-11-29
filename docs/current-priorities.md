# 当前工作优先级

本文只描述当前需要处理的事项，不重复历史阶段的实现细节。阶段完成情况以 [路线图](roadmap.md) 为准，审计证据以 [进度审计](progress-audit.md) 为准。

## 本轮工程改进（2026-08-12）

本轮在不改变 R10 历史口径和资料治理边界的前提下，新增一条 Portfolio 工程质量主线。完整评审见 [工程评审](engineering-review-2026-08-12.md)，可执行步骤见 [实施计划](superpowers/plans/2026-08-12-devicecopilot-portfolio-improvement.md)。顺序为：先修复资源控制、MCP batch 和一次性 token 持久化边界，再补齐前端诊断—工单—协作闭环，最后收敛质量门禁和 README/演示文档。前端属于本轮必须完成的范围，不再以“已有骨架”视为完成。

当前工程改进的验收条件是：客户可以完成设备登记、受控诊断、引用查看和工单确认；客服/工程师可以从客服队列选择可见工单，并完成分派、状态流转、评论/内部备注和维修结果；关键查询和写操作有可操作的 loading/error/empty/success 状态；Go、Python、前端和本机检查结果可复现；Docker/Compose 仍需另行获得明确授权。

截至 2026-08-12，上述 Portfolio 工程批次已完成。Go 默认本机绑定、注册/诊断资源控制、MCP batch 上限、一次性 token 持久化脱敏，以及前端状态操作、协作表单重置/回填、查询错误重试、会话失效和路由懒加载均已落地；最终门禁与剩余风险见 [工程评审最终复评](engineering-review-2026-08-12.md#8-本轮已完成与最终复评2026-08-12)。当前优先级回到 R10 coverage gap 和真实资料治理，容器验证仍等待明确授权。

后续加固批次正在闭合本机可验证的残余风险：API 安全响应头、MCP actor 并发/累计响应上限和 React vendor 分包已实现；最小客服队列随后在不引入新基础设施的前提下完成。跨实例共享限流、高并发/运营级客服队列、工单 WebSocket、附件/图片扫描和完整开发依赖审计继续作为明确 deferred risk，不在没有 ADR、运行基础设施或可靠审计结果时强行实现。

## P0：R10 v4 覆盖队列

当前 R10 状态为 quality_passed_coverage_limited。最新报告 [20260809T160518Z](../eval/reports/generated/r10-open-firmware-v4-coverage-ops/20260809T160518Z/report.json) 中，3 条 supported 全部命中 Top-10；47 条 coverage gap 均零命中并安全 handoff；负向危险意图门禁和引用校验均通过。

首轮高风险队列有 13 条：9 条是 blocked_dependency，4 条是 no_allowed_candidate。它们不是检索“失败后强行修排序”的事项，而是缺少可合规使用、可形成直接证据的资料。处理时按以下顺序进行：

1. 先确认 blocker 是否仍成立，以及是否存在官方白名单内的固定 commit 文本候选。
2. 候选满足版本、哈希、许可证、范围和 local-only 规则后，才通过既有 Go 摄取流程登记。
3. 摄取完成后重新运行品牌、型号、固件、层级、版本、citation 和安全门；只有直接支持问题时才转为 supported。
4. 任一步不成立就保留 coverage_gap + handoff 与机器可读 blocker，不扩大检索范围，也不以相似 chunk 补 gold。

本机预览使用：

~~~bash
make r10-v4-cycle R10_V4_ARGS=--dry-run
~~~

真实周期必须由管理员显式发起，并且会写入资料治理与评测审计：

~~~bash
R10_COVERAGE_ACTOR_ID="管理员 UUID" make r10-v4-cycle
~~~

完整约束与队列含义见 [R10 v4 资料覆盖运营闭环](r10-v4-coverage-ops.md)。

## P1：保持资料与外发边界

- 机器身份 local-ai-reviewer-v1 只能处理官方白名单内、固定版本且许可明确的 local-only 原件；不能使用或伪装成人工 reviewer。
- DeepSeek 严格质量当前 4/4 通过，但外发仍只限 12 个已审核 Klipper revision 的最多 3 个证据片段。任何新增资料都需要真实管理员对固定 source/revision/hash 单独签署。
- Sovol PDF 已独立验收通过，可用于本地检索；RRF 已独立验收通过，只能作为 reprap_firmware 生态层资料，二者均不进入 R10 分母。

## P2：验证与展示口径

常规改动或文档更新后运行 make check；需要完整本机验证时使用 make local-verify。严格 DeepSeek、R10 v4、RRF 和 Sovol 都是显式、彼此独立的质量入口，不应由网页刷新或普通启动触发。

前端可以展示最新脱敏质量快照和来源治理元数据，但不能触发评测、资料发现、摄取或外发许可。对外展示时只说明“质量通过、覆盖受限”，不要把当前资料规模或 4 条受控 DeepSeek 样本描述为完整产品覆盖。

## 不在当前范围内

- 无目标扩大 Klipper/Marlin 全量源码，或导入论坛、搜索结果、许可证不明 PDF。
- R10 之外的图片 OCR、家电迁移、WebSocket、Docker、CI/CD 或新检索框架。
- 把 R7/R10 的历史指标、v3 的 18/32 与 v4 的 3/47 混合使用。

历史 R5–R9、R10 v1–v3 的执行记录可从 [历史执行入口](next-phase.md) 访问；它们不构成当前待办清单。
