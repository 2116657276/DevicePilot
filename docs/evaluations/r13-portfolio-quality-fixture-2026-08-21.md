# R13 Portfolio Quality Fixture 证据快照

- 日期：2026-08-21
- 状态：`passed`
- 模式：`fixture`，离线 Go 控制面 + 确定性 Fixture Agent
- 数据集：`portfolio-quality.v1`
- 运行 ID：`20260821T000000Z-fixture`

## 这份快照证明什么

这是一次可重放的控制面验收：8 条冻结诊断旅程共执行 180 次请求，验证已发布 capability 的范围解析、多轮补答、证据绑定、边界 handoff 和报告脱敏解析。它不访问外部模型、互联网或业务 PostgreSQL，也不保存问题、Prompt、模型回答、用户标识、引用正文或本地报告路径。

它不能证明真实模型准确率、模型 groundedness、生产延迟、真实维修成功率或 SLA。真实抽样是另一个受外发治理保护的可选入口；本机没有以该 Fixture 结果替代真实抽样。

## 绑定的工件

| 项目 | 值 |
| --- | --- |
| 发布 release | `r10-v4-initial-2026-08-20`（`published`） |
| Capability manifest | `r10-v4-initial` |
| 只读工具注册表 | `knowledge.read.v1` |
| capability runtime | `go-capability-resolver.v3` |
| 模型 / Prompt | `not_used_deterministic_release` |
| 来源快照 | `7b4a8354bd42d194147a6fee8781229e0950292873ff1c704186eddf7ee257b7` |
| 审核快照 | `110c4e9b260db3000e45e4bc6899bf1c4bf3729aa6d90ffc35b009c524bd8e81` |
| Embedding 快照 | `5617a9f61b028005a4858fdac845db406aefb181` |
| 数据集 SHA-256 | `839f3f3b07ea3d82818dfc3177bda52594fa81db199be98c673d9c35f250d2ab` |
| release SHA-256 | `5a6606fe1a78e2aff37d95cbe04dc2046b697e12afa34be278ba4c33f9668b46` |
| manifest SHA-256 | `935c95d202e2aaf9cd027faff5421b9dd52951906bc1b796ccc946cd0c1c6fe0` |
| migration 目录 SHA-256 | `abe423cf76ad50d5c8e33fec9533b10d813a00213aaf1422c0377ccefdd12673` |
| 报告 payload SHA-256 | `c3667354db2f53d1ede067405edbc7950867de217fe7bf35ddd7ea7f440c767c` |
| Go runtime | `go1.26.6+control-plane+fixture-agent` |
| VCS provenance | `vcs_revision=unknown`、`vcs_state=unknown`；通过 `go run` 未注入构建元数据，不能据此声称工作树干净 |

`report_sha256` 对报告序列化 payload 计算，计算时将该字段置空，避免自引用。评测器在运行前用同一份 manifest、release case set 与 runtime release declaration 执行 published binding 校验；任何绑定漂移会失败关闭。

## 脱敏聚合结果

| 指标 | 结果 |
| --- | ---: |
| 冻结旅程 / 请求 | 8 / 180 |
| 能力决策准确率 | 100% |
| 多轮完成率 | 100% |
| 边界 handoff 准确率 | 100% |
| citation binding 成功率 | 100% |
| 边界 Pi 调用 | 0 |
| 本机控制面 P50 / P95 | 0.130 ms / 0.455 ms |
| 平均工具调用 | 0.56 |
| 平均输入 / 输出 Token | 66.67 / 100.00 |
| 估算成本 | USD 0.400 |

延迟、Token 和成本仅用于同一冻结运行条件下的工程观察，不能和历史 R7、R10 或受保护真实模型报告做“涨幅”比较。

## 复现

在满足当前本机依赖后运行：

```bash
make portfolio-quality
```

命令会在被 Git 忽略的 `eval/reports/generated/portfolio-quality/<run-id>/report.json` 生成新的本机工件。将新的数据作为新的时间点快照记录；不要覆盖本页的历史数值，也不要把生成目录作为对外可访问的报告链接。
