# 当前进度与事实审计

审计基线为 2026-12-01 本地 `release/stage-2-platform @ 83c22b8`。以 Git 提交、仓库脱敏报告和本机正式制品为依据。

| 事项 | 核对结果 | 口径 |
| --- | --- | --- |
| Go / Pi / Python | Go 管理业务规则、鉴权、状态、审计和全部业务写入。Pi 通过七个只读 MCP 工具取证，Python 处理解析、Embedding 和离线数据 | [架构](architecture.md) · [Agent 设计](agent-design.md) |
| Phase 0 / 1A | OrbStack 和固定配额隔离入口已落地。`219e778` 落地检索、引用授权、异步恢复、并发幂等、多轮上下文、Python 解析及剖析修复 | [优先级与提交索引](current-priorities.md#已完成与归档) |
| 实验 1 Stage-1 | `251176f` 控制面 20 VU 三分钟稳态 369,552 请求，2,052.75 req/s、P95 30.80 ms、0% 错误，`-race` 无告警。宽范围原查询阶段 EXPLAIN 耗时降 35.7%、共享命中块降 81.8% | 控制面无外部模型。原预向量检索 20 VU P95 231.11 ms，高于 80 ms 门槛。[实验 1](evaluations/exp1-pgvector-perf-2026-11-30.md) |
| 实验 1 Stage-2 | `1099776` 范围过滤补测候选不足 31/48 → 0/48，1% Recall@10 10% → 100%。`eb668d2` 独立微基准 6,808 → 24 B/op，`f9a191e` 记录两项结果 | 低选择率深扫开销上升，38.09% 组 Recall@10 为 66.25%。无新 k6 或控制面 pprof。[补测及计划](evaluations/exp1-pgvector-perf-2026-11-30.md#9-2026-12-01-补测--hnsw-过滤后召回与控制面分配) |
| 实验 2 | Worker 强杀附件与入库合计 20/20 恢复，0 重复。缺对象首次取消，事务失败补偿，孤儿 10/10 清扫无误删。20 并发同键均返回 202 | 运行基线 `251176f`，归档 `6a9a6ba`。知识解析采用可控替身，救援演练参数 10/15 s。[实验 2](evaluations/exp2-river-chaos-2026-11-30.md) |
| 实验 3 | `83c22b8`，40 题 `deepseek-v4-flash` 双组，4/4 通过。C+D+E 24/24，A+B 引用 41/41（直接 RAG 3/21）、非法落库 0/47、误接管 1/16（B03）。16 道边界题零模型调用，P50/P95 10/21 ms，协议错误 0 | E03/E06 由 Pi 接管，E05 由 Go 后置守卫以 `policy_denied` 拦截。DevicePilot 91,231 Token（较重构前 +29.3%）、¥0.4432、题级 P95 12.07 s，两组费用合计 ¥0.7492。[实验 3](evaluations/exp3-deepseek-ablation-2026-12-01.md) |

实验 3 的离线预演、真实双组结果和落库审计按 [评测规范](evaluation.md) 分别解释。归档报告记录该轮 `make check`、`make release-scan` 和 Go 竞态回归通过，以及当时的 npm 审计告警。真实实验使用独立语料，受控外发不构成发布能力变更。现有证据覆盖本机给定场景，维修成功率、生产 SLA 与公网交付未验收。

2026 年 8 月 P1/P2 和 R13 为历史基线。R13 Fixture 的 8 条冻结旅程和反馈投影仍可复现，各项数字按原快照解读。[P1/P2 索引](current-priorities.md#2026-年-8-月基线) · [R13 记分卡](evaluations/r13-portfolio-quality-fixture-2026-08-21.md)
