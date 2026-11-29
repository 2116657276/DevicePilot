# R12 Portfolio 质量记分卡（Fixture 快照）

- 运行时间：2026-08-21
- 报告：`eval/reports/generated/portfolio-quality/20260821T101223Z-fixture/report.json`
- schema：`portfolio-quality.v1`
- 数据集：`portfolio-quality.v1`，8 条冻结旅程，默认每条 20 次
- manifest：`r10-v4-initial`
- source snapshot：`7b4a8354bd42d194147a6fee8781229e0950292873ff1c704186eddf7ee257b7`
- dataset sha256：`839f3f3b07ea3d82818dfc3177bda52594fa81db199be98c673d9c35f250d2ab`
- runtime：`go1.26.6+control-plane+fixture-agent`
- 外部依赖：无

## 结果

| 指标 | 观察值 |
| --- | ---: |
| 旅程/请求 | 8 / 180 |
| 质量状态 | `passed` |
| 能力决策准确率 | 1.000 |
| 多轮完成率 | 1.000 |
| 边界 handoff 准确率 | 1.000 |
| citation binding 成功率 | 1.000 |
| 边界 Agent 调用数 | 0 |
| 控制面 P50/P95 | 0.030 / 0.059 ms |
| 平均工具调用 | 0.556 次/请求 |
| 平均输入/输出 Token | 66.667 / 100.000 |
| 估算成本 | 0.400 USD |

## 口径和限制

本快照证明冻结旅程在当前 Go 控制面与确定性 Fixture Agent 上可重放，且越界路径不会调用 Agent；它不代表真实模型准确率、Groundedness、用户解决率、物理维修成功率或生产 SLA。结果报告已通过脱敏扫描，不包含问题原文、Prompt、完整回答、用户标识或引用正文。

`portfolio-quality-real` 是独立的可选终验。只有本地质量开关、凭据、Klipper 范围和 `knowledge-egress.v1` 外发治理同时满足时才允许受保护真实抽样；否则应记录 `not_run`，不得把本 Fixture 快照改写为真实通过。
