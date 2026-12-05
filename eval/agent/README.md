# Agent 评测集

R5 的 30 条确定性 Agent 评测集已冻结为 [`r5-agent-v1.json`](r5-agent-v1.json)，并由 `cmd/eval-agent` 使用固定模型、固定只读工具摘要和真实 Go Application 离线执行通过。最近一次脱敏报告为 `eval/reports/generated/r5-agent/20260803T130000Z/`，30/30 通过。它覆盖缺失信息、危险操作、无证据、工具失败、转人工、草稿完整性、重复请求和越权读取/写入。R5.1 已完成运行记录持久化，故障矩阵最近完成 10/11 项，F-11 事件游标恢复和真实 DeepSeek 抽样仍需单独执行；不能把固定假模型结果、迁移通过或单次 R4 smoke 当作 Agent 质量指标。

## v2 离线端到端对照

`ablation-v2-contract.json` 提供 11 道合成契约题。固定 RAG 和 Pi R7 Fixture 共享 Go Application 能力门、证据范围和内存 Store，结果记录候选、MCP 出包、Runner 引用、Go 回包和持久化对账。建议先用已有 Node 26 离线构建产物，再运行：

```sh
GOPROXY=off go test ./internal/eval/ablation ./cmd/eval-agent-ablation-v2
GOPROXY=off go run ./cmd/eval-agent-ablation-v2 -mode fixture \
  -output eval/reports/generated/agent-ablation-v2/contract-local
```

输出目录必须是新路径。历史 `real-ablation-v1.json` 通过同目录 SHA-256 复核。保留集的题面和标签分别是 `ablation-v2-holdout.json` 与 `ablation-v2-holdout-labels.json`。从根目录运行 `shasum -a 256 -c eval/agent/ablation-v2-holdout.sha256`。保留题用 `-dataset` 和 `-dataset-sha256` 加载输入。用 `-labels` 和 `-labels-sha256` 写出独立的评分记录，标签在双臂执行和观测落盘后加载。根据本批结果调参或改语料时将本批用作回归集。

合成知识重放用于检查 Go 路由、计分和取证边界。真实语料的离线复跑使用 `-mode postgres-fixture`，并将 `ABLATION_DATABASE_URL` 指向独立 `devicepilot_*_eval` 数据库，`AI_SERVICE_URL` 指向隔离 Python 模型服务，`INTERNAL_SHARED_SECRET` 使用同栈密钥。先按[隔离复测](../../docs/evaluation.md#p0-完整模型隔离复测)装载已登记语料和固定 BGE-M3 快照，构建 Pi Fixture，在同一隔离网络运行命令。历史集传入 `-manifest data/capabilities/diagnostic-capabilities-eval-v1.json`，保留集使用默认发布清单。执行器生成真实账号、会话和引用，并核对运行前后语料指纹。每次使用新的输出目录。

阶段 1 联合复测已完成历史 40 题与保留集 24 题的 PostgreSQL 双臂工程验证。真实模型及费用为 `not_run`，空引用分母为 N/A，主张支持度和有效回答覆盖率待独立语义评分。[评测与现有结果](../../docs/evaluation.md#阶段-1-任务-3-联合复测)
