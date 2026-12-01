# 当前工作优先级

截至 2026-12-01，最新真实消融的源码基线为 `83c22b8`。公开展示以默认分支和对应作品集标签为准，各实验仍按下表的实际源码或运行版本核对。

## 已完成与归档

| 阶段 | 实现与结果 | 核对入口 |
| --- | --- | --- |
| Phase 0 | OrbStack 隔离运行、批准的 Voron Fixture 装载、固定配额评测配置。相关提交 `21830a9`、`69de49d`、`ef8accf` | [ADR 0016](adr/0016-local-orbstack-fixture.md) |
| Phase 1A | `219e778` 完成 HNSW 索引与混合召回、引用批量复核、范围授权、River 救援配置、MinIO 补偿与对账、事务级并发幂等、多轮会话状态、Python 解析解阻塞与回环 pprof | [系统架构](architecture.md) · [数据库](database.md) |
| 实验 1 | `251176f` 对应控制面 k6、pprof、竞态日志与原查询阶段的 EXPLAIN。后续 `1099776` 修复过滤召回，`eb668d2` 优化身份归一化分配，`f9a191e` 汇总补测。两项后续改动均无新 k6 | [实验 1 正式报告](evaluations/exp1-pgvector-perf-2026-11-30.md) |
| 实验 2 | `251176f` 运行，`6a9a6ba` 归档。Worker 强杀 20/20 恢复、孤儿 10/10 清理、20 并发同键无误报 409 | [实验 2 正式报告](evaluations/exp2-river-chaos-2026-11-30.md) |
| 实验 3 | `83c22b8` 已完成 Go 后置请求守卫、步骤安全净化、摘录与切块修复、取证不足时有限补查。40 题真实双组消融 4/4 达标。B03 仍因缺运动校准证据接管，Token 与题级尾延迟增加 | [实验 3 正式报告](evaluations/exp3-deepseek-ablation-2026-12-01.md) |

## 当前维护边界

- 以 Git 提交和脱敏报告为验收基准。实验 1 的并发数值只属于旧测量版本，实验 3 的安全与质量结论只属于该 40 题及单次双组运行。完整口径见 [进度与事实审计](progress-audit.md)。
- R10 v4 已发布能力、P1 Ender-3 S1 候选与实验 3 受控语料各有独立边界。P1 candidate v2 的历史候选验证为 17/17，发布仍需真实审核与审批。[P1 v2 验收](evaluations/p1-capability-release-v2-2026-08-30.md)
- 公开部署处于 [ADR 0015](adr/0015-public-deployment-prerequisites.md) 研究阶段。本机原生与 OrbStack 隔离入口见 [运行手册](runbook.md) 和 [仓库首页](../README.md#orbstack-隔离运行)。

## 2026 年 8 月基线

[8 月开发计划](development-plan.md) 保留 P1/P2/P3 当时的阶段划分。[P1 候选技术复核](evaluations/p1-capability-release-review-2026-08-28.md)、[P2 诊断工作台](evaluations/p2-diagnostic-workspace-2026-08-28.md)、[P2 集成证据](evaluations/p2-integration-evidence-2026-08-28.md) 和 [R13 Fixture 记分卡](evaluations/r13-portfolio-quality-fixture-2026-08-21.md) 供回归追溯。
