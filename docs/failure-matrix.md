# R5 故障矩阵与恢复证据

本文冻结 R5 的故障注入顺序和证据格式。故障测试必须使用隔离数据库、专用 MinIO bucket 和虚构账号，不得污染持久演示库。当前入口为 `make r5-fault-matrix`，最近一次运行 `20260803T160000Z` 为 11 项通过、0 项阻塞、0 项失败；报告位于 `eval/reports/generated/failure-matrix/20260803T160000Z/`。F-01 已使用项目 `.env` 派生的专用 PostgreSQL 连接完成真实事务回滚，F-11 已用 HTTP handler 验证诊断历史和 SSE 断线恢复，其余场景仍主要验证 Application/内存适配器边界，不替代真实 MinIO、River、Python 进程证据。

当前 F-01 至 F-11 均已通过确定性证据，其中 F-01 保留真实 PostgreSQL 行计数和清理结果，F-11 保留历史 sequence、首次 SSE 回放和 `Last-Event-ID` 重连不重复消息的证据。

## 故障场景

| ID | 注入点 | 预期业务行为 | 必须保留的证据 | 清理/恢复 |
| --- | --- | --- | --- | --- |
| F-01 | PostgreSQL 事务提交前回滚 | 工单、事件、审计、幂等或 Agent 记录全部回滚 | transaction error、对象 ID、数据库计数前后对比 | 重试相同幂等键，确认没有半条事实 |
| F-02 | MinIO 原件缺失或预签名失败 | revision 进入依赖失败，不得进入 `active` | object key、revision 状态、错误分类、审计 | 修复对象或撤销 revision，再按支持的 retry 流程恢复 |
| F-03 | Python/DeepSeek 超时 | 诊断安全转人工；普通工单能力不受影响 | agent run 状态、timeout、handoff 原因 | 使用固定假模型重放，不能把超时改成成功 |
| F-04 | Embedding 维度或模型版本错误 | 解析结果拒绝提交，旧活动索引不变 | 期望/实际维度、revision、batch、失败原因 | 修复模型配置后重新提交新 batch |
| F-05 | River 重复投递 | 只产生一个有效索引 batch，不重复写入引用 | job ID、幂等键、chunk/embedding 计数 | 重启 worker，运行索引对账 |
| F-06 | Worker 崩溃后重启 | 未完成任务可重试，已完成任务不重复副作用 | job 状态、重试次数、最后错误 | 重新启动 worker，确认最终状态和审计连续 |
| F-07 | MCP 未启用/越权/超时/非法响应 | Go 拒绝调用或结果，诊断转人工，不写正式工单 | 工具名、错误分类、actor、参数哈希 | 恢复 MCP 后用相同 run ID 或幂等键重放 |
| F-08 | revision 撤销 | 撤销后不能生成新 citation；历史消息仍可显示摘要 | revision 状态、引用校验结果、历史消息 ID | 不恢复旧 revision；如需修订，登记新 revision |
| F-09 | 幂等键参数冲突 | 返回 `409 idempotency_conflict`，不产生第二副作用 | 原/新 request hash、action、actor、对象 | 使用原参数查询结果，或生成新幂等键并人工确认 |
| F-10 | 草稿 token 重放/过期/哈希变化 | 返回稳定审批错误，不创建正式工单 | draft hash、token 消费时间、错误码、审计 | 重新生成草稿；旧 token 永不复活 |
| F-11 | SSE 断线或消息响应丢失 | 以诊断消息或事件游标恢复，不重复创建消息/工单 | Last-Event-ID、消息 ID、结果哈希 | 断线重连并核对消息序列 |

## 统一证据格式

每个场景写入 `eval/reports/generated/failure-matrix/<run-id>/`：

```text
scenario.json       # 注入方式、环境和预期
observed.json        # 状态码、错误分类、对象 ID、结果哈希
audit.jsonl          # 脱敏审计摘要
recovery.md          # 重试、补偿和清理结果
redaction-check.md   # 无 token、密码、完整提示词和附件正文
```

`observed.json` 只能记录稳定 ID、状态、哈希、计数、耗时和错误类别；不得复制 SQL、密钥、模型思维过程或未授权资料正文。所有场景必须注明迁移版本、source/revision 快照、Embedding snapshot、代码版本和执行者。

可复现入口：

```text
make r5-fault-matrix R5_RUN_ID=20260803T160000Z
```

入口会先加载项目根目录被 Git 忽略的 `.env`，并将 `DATABASE_URL` 派生为 `TEST_DATABASE_URL`；F-01 因此在本机专用数据库可用时自动执行真实 PostgreSQL 事务回滚。未配置数据库时 F-01 会安全保持 `blocked`；这种环境不足不能替代真实 PostgreSQL 证据。F-11 已完成事件历史和游标恢复验证。报告中的 `blocked` 不计入 R5 故障门禁通过。

## 通过条件

R5.2 的故障门禁要求每个场景都有可复现的注入方式、预期行为、观察证据、恢复步骤和清理结果。任何出现半条业务事实、越权资料、正式工单重复、审批重复消费、撤销 revision 新引用或把依赖错误伪装成成功的场景，均判定 R5 失败，先修复安全边界再继续其他阶段。
