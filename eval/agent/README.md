# Agent 评测集

R5 的 30 条确定性 Agent 评测集已冻结为 [`r5-agent-v1.json`](r5-agent-v1.json)，并由 `cmd/eval-agent` 使用固定模型、固定只读工具摘要和真实 Go Application 离线执行通过。最近一次脱敏报告为 `eval/reports/generated/r5-agent/20260803T130000Z/`，30/30 通过。它覆盖缺失信息、危险操作、无证据、工具失败、转人工、草稿完整性、重复请求和越权读取/写入。R5.1 已完成运行记录持久化，故障矩阵最近完成 10/11 项，F-11 事件游标恢复和真实 DeepSeek 抽样仍需单独执行；不能把固定假模型结果、迁移通过或单次 R4 smoke 当作 Agent 质量指标。
