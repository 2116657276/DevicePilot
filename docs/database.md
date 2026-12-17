# PostgreSQL 数据模型与事务边界

## 当前迁移状态（仓库 schema 为 0001—0025）

当前仓库包含 goose `0001`—`0025` 与独立的 River 迁移。实际实例版本以迁移状态为准。R10 v1 的 32 个 active revision、564 个 chunk/embedding 和 12 个型号是历史评测快照，不是当前库规模；当前资料边界以 [R10 v4 覆盖运营](r10-v4-coverage-ops.md) 和来源 registry 为准。

`0007` 建立规范型号和资料层级；`0008` 加入工单协作；`0009` 约束七个只读知识工具；`0010`/`0011` 加入固件范围与目录回填；`0012` 固化严格质量 finalizer 摘要。`0013`—`0015` 为 Pi runtime 的 route、工具轮次、取消与用量增加有界观测字段；`0016_diagnostic_outcomes.sql` 新增用户结果反馈表；`0017_pi_run_cache_observability.sql` 增加单次运行缓存命中观测；`0018_diagnostic_attachments.sql` 新增受控文本附件元数据和诊断消息关联表。`0019` 收口 Pi 单 Agent 路由，`0020` 增加诊断幂等预占，`0021` 新增 HNSW 与检索索引，`0022` 增加附件上传预留以应对提交回执丢失，`0023` 拆分独立知识解析队列 `knowledge_parse`，`0024` 增加离线知识快照暂存与激活表，`0025` 将 `document_embeddings_active_vector_idx` 切换为 `halfvec(1024)` 表达式 HNSW 索引（查询时仍以全精度 `vector(1024)` 重排）。完整序列见 [迁移目录](../db/migrations/)。

PostgreSQL + pgvector 是唯一事实存储和向量检索存储。MinIO 保存原始资料和诊断附件；`tsvector`、pgvector、chunk 和 embedding 是可重建派生数据，但历史引用必须保留当时的 revision/chunk 标识。MySQL、Qdrant 永久排除；Redis 不在默认数据或任务平面。

数据库通过 goose 追加迁移，生产环境不自动迁移。Go Application 是业务写入者，Python 不连接 PostgreSQL；领域层不依赖 pgx、MinIO、River 或具体 Agent 框架。所有时间以 UTC 存储。

## 表分类与当前/目标状态

| 分类 | 当前表 | R5/R8/R10 目标表 | 写入者 | 核心不变量 |
| --- | --- | --- | --- | --- |
| 身份与权限 | `users`、`user_sessions` | 无新增 | Go Identity | email 唯一；会话可撤销且过期失效 |
| 产品与设备 | `product_models`、`devices` | `knowledge_revision_models` | Go Device/Catalog | 规范型号 ID、品牌/型号范围和覆盖等级不可越权；未知输入可暂不绑定 ID |
| 知识来源 | `knowledge_sources`、`knowledge_documents`、`document_revisions` | 管理 API 只新增登记入口 | Go Knowledge/Worker | 来源、许可证、版本、哈希不可覆盖 |
| 文档派生 | `document_chunks`、`document_embeddings` | 无新增 | Go Worker | revision、chunk 哈希、模型维度一致 |
| 诊断 | `diagnostic_sessions`、`diagnostic_messages`、`agent_runs`、`tool_executions`、`retrieval_citations` | 无（R5.1 已落地） | Go Application | run、工具、引用与消息关联 |
| 结果反馈 | `diagnostic_outcomes` | 无 | Go Application | 每条诊断消息仅一条当前反馈；只能由消息所属 actor 更正 |
| 维修结果聚合 | `work_order_repairs` + `work_orders` | 无 | Go Application 只读聚合 | 只返回状态/数量/部件使用计数，不返回维修正文或操作者 |
| 工单/诊断附件 | `diagnostic_attachments`（批次 A） | 无 | Go Attachment | 原始字节在 MinIO；元数据、状态、哈希和关联对象在 PostgreSQL；对象 ACL 不可绕过 |
| 审批/审计 | `audit_logs`、`idempotency_records` | 不新增通用 `approvals` | Go Application | 草稿 token 一次消费，幂等键绑定请求哈希 |
| 异步任务 | River 自有表 | 批次 B 查询/重试，不直接修改队列表 | Go Worker/Task Ops | 事务内唯一投递、可重试、低敏查询、可对账 |

## R5.1 三张运行记录表

### `agent_runs`（已实现）

字段：`id uuid primary key`、`session_id`、`device_id`、`actor_id`、`provider`、`model`、`schema_version`、`input_hash`、`result_hash`、`status`、`handoff_reason`、`error_class`、`runtime`、`route`、`model_calls`、`tool_calls`、`tool_turns`、`cached_tool_calls`、`deferred_tool_calls`、Token/成本摘要、`started_at`、`finished_at`、`created_at`。`session_id`、`device_id` 和 `actor_id` 使用外键校验；`status` 只能是 `running`、`succeeded`、`failed`、`safe_degraded`、`handed_off`。对于 Pi，实际调用与单次运行内缓存命中之和不能超过工具 turn；只持久化缓存命中数，不保存缓存键或内容。不保存 prompt、响应正文、token、附件正文或思维过程。

### `tool_executions`（已实现）

字段：`id uuid primary key`、`agent_run_id`、`step_no`、`tool_name`、`parameter_hash`、`status`、`result_summary`、`citation_count`、`error_class`、`duration_ms`、`created_at`。`agent_run_id` 必须存在；`step_no` 在一个 run 内唯一；工具名只能来自 `knowledge.read.v1` 登记表；摘要长度和参数哈希格式受约束。

### `retrieval_citations`（已实现）

字段：`id uuid primary key`、`diagnostic_message_id`、`revision_id`、`chunk_id`、`citation_order`、`content_hash`、`access_checked`、`created_at`。revision/chunk 必须真实存在且属于同一 revision；`citation_order` 在消息内唯一；`access_checked=true` 才允许对用户展示。撤销 revision 禁止新引用，但不删除历史记录。

### `diagnostic_outcomes`（0016）

字段：`id`、`diagnostic_message_id`、`actor_id`、`result_hash`、`manifest_id`、`capability_id`、`capability_status`、`evidence_status`、`outcome`、`created_at`、`updated_at`。`diagnostic_message_id` 唯一，因此用户写入是当前结果的 upsert，而不是追加评分日志；`outcome` 只能是 `resolved`、`still_investigating` 或 `needs_handoff`。管理员接口只按 release/capability/有限状态聚合，绝不返回 actor、设备、会话、问题、回答或引用正文。

## 已实现核心字段目录

| 表 | 必要字段 | 约束/索引 |
| --- | --- | --- |
| `users` | `id`、`email`、`password_hash`、`display_name`、`role`、`created_at` | email 唯一；角色固定为 customer/support_agent/technician/admin |
| `user_sessions` | `id`、`user_id`、`token_hash`、`created_at`、`expires_at`、`revoked_at` | 只允许未撤销且未过期会话；不保存明文 token |
| `devices` | `id`、`owner_id`、`brand`、`model`、`serial_number`、购买日期、备注、创建时间 | owner 过滤；序列号组合唯一 |
| `diagnostic_sessions` | `id`、`device_id`、`owner_id`、`status`、`created_at`、`updated_at` | owner 必须能访问 device；状态受领域规则限制 |
| `diagnostic_messages` | `id`、`session_id`、`actor_id`、`content`、`result_json`、`result_hash`、`idempotency_key`、`created_at` | actor+action+key 幂等；内容按保留策略处理 |
| `agent_runs` | `session_id`、`device_id`、`actor_id`、`runtime`、`route`、`model_calls`、`tool_calls`、`tool_turns`、`cached_tool_calls`、Token/成本、`result_hash`、状态与时间 | 当前 Pi route 为 `single`；字段只记录有界摘要，不保存 prompt/正文/缓存键或思维过程 |
| `diagnostic_outcomes` | `diagnostic_message_id`、`actor_id`、`result_hash`、manifest/capability/证据状态、`outcome`、时间 | 每条消息唯一；所有权校验后 upsert；聚合索引只使用低基数状态 |
| `work_orders` | `id`、`number`、`device_id`、`owner_id`、`status`、`description`、`priority`、草稿哈希、确认 token hash、有效期/消费时间 | 编号唯一；状态/优先级 CHECK；token 不保存原文 |
| `work_order_events` | `sequence`、`work_order_id`、`type`、`actor_id`、前后状态、`data`、`created_at` | sequence 是事件补偿游标；只追加 |
| `idempotency_records` | actor、action、object、key、request_hash、response_json、created_at | 相同键相同参数复用；不同参数返回冲突 |
| `audit_logs` | request/trace/correlation、actor/role、对象、动作、工具、参数哈希、结果摘要、错误、前后状态、数据版本、时间 | 只追加；禁止敏感正文 |
| `knowledge_sources` | 来源、标题、发布者、URL、terms、获取时间、许可证、用途、哈希、品牌/型号、外发开关、审核状态 | source/revision 唯一；按状态、可见性和时间索引 |
| `document_revisions` | revision、内容哈希、状态、parser version、适用型号、object key、index batch、失败原因、时间 | revision+hash 唯一；状态索引 |
| `document_chunks` | revision、chunk index、标题/章节/页码、正文、content hash、语言、parser version、tsvector | revision+index+hash 唯一；全文 GIN |
| `document_embeddings` | chunk、model/version、dimensions、vector、batch、normalized、active、时间 | BGE-M3 1024 维；模型批次唯一；HNSW |

### `product_models` 与资料范围（0007，代码已实现）

`product_models` 是规范化设备目录：`id`、`category`、`brand`、`family`、`model`、`aliases`、`firmware_family`、`coverage_level`、`status`、`created_at`。`devices.product_model_id` 可空，兼容历史自由文本输入；只有唯一解析结果才写入。`status=planned`、`status=reference_only` 的记录可以被目录工具显式展示，但不能被当作 active 诊断覆盖。

`knowledge_sources.knowledge_layer` 和 `document_revisions.knowledge_layer` 固定为 `exact_model`、`model_family`、`firmware_ecosystem` 或 `generic_repair`。`knowledge_revision_models` 将 exact/model-family revision 与规范型号关联；固件生态和通用维修资料不绑定具体品牌，只有检索降级时才允许作为证据，并必须显示层级。

## 事务边界

| 用例 | 必须在同一 PostgreSQL 事务内完成 | 事务外副作用/补偿 |
| --- | --- | --- |
| 工单确认 | 草稿锁定、token 校验/消费、工单创建、首个事件、审计、幂等记录 | 无；提交后才返回成功 |
| 状态转移 | 状态锁定、领域校验、状态更新、事件、审计、幂等结果 | 无；非法转移完全回滚 |
| Agent 诊断记录（R5.1） | 消息、agent run、工具摘要、引用、审计、幂等结果 | 无；响应丢失按同一幂等键恢复 |
| 诊断结果反馈（R12） | 消息所有权、result hash、manifest/capability/evidence 摘要、当前 outcome、审计 | 无；同一消息更新为当前三态结果，不复制到知识或发布工件 |
| 来源登记任务 | source、document、revision、对象元数据、审计、River `InsertTx` | MinIO 先上传；数据库失败后尝试删除临时对象 |
| 诊断附件 | 附件元数据、River `InsertTx`、审计和幂等结果 | 同 actor 同键通过事务咨询锁串行化，事务失败、幂等重放时清理临时对象 |
| 解析结果提交 | revision 锁定、chunk、embedding、索引状态、失败原因、审计 | 无；按 revision+batch 幂等重试 |
| revision 撤销 | revision 锁定、撤销状态、停止新检索、审计、幂等结果 | 历史引用保留 |

MinIO 不参与 PostgreSQL 事务，固定流程为：

```text
MinIO 上传并校验哈希
→ PostgreSQL 事务登记 source/revision/object
→ 同一事务 River InsertTx
→ 事务失败时尝试删除临时对象
→ 崩溃遗留由 reconcile-objects 离线对账
```

## 状态与检索关系

```text
knowledge_sources
  └── knowledge_documents
        └── document_revisions
              ├── document_chunks
              │     └── document_embeddings
              └── River parse/index jobs

diagnostic_sessions
  └── diagnostic_messages
        ├── retrieval_citations → revision → chunk
        └── agent_runs → tool_executions
        └── diagnostic_outcomes (每消息一个当前反馈)

product_models
  ├── devices.product_model_id
  └── knowledge_revision_models → document_revisions
```

检索限于权限、型号、固件、来源和版本允许的 revision/chunk。有向量时按同一范围执行词法与向量检索并融合排序。当前 HNSW 在候选扫描中应用范围过滤与迭代，候选不足才回退到同范围精确查询。最终写入前，Go 批量复核引用的主键、内容哈希、原文片段、访问权限和发布证据范围。[实验 1 查询计划](evaluations/exp1-pgvector-perf-2026-11-30.md)

撤销后停止新引用，历史诊断仍保留 citation ID、revision、chunk 和内容哈希。向量或全文索引可重建，但不得因为可重建而删除来源和版本事实。

## 保留、删除与对账

- 工单事件、审计、Agent run、工具摘要和引用默认追加保留；纠错使用新事件，不物理覆盖。
- `work_order_events.sequence` 是 R8.2 唯一事件游标；事件列表按 `afterSequence` 有限读取，SSE 只回放和传输已提交事件，断线后仍从该表补偿，不增加消息队列或 WebSocket 事实表。
- 会话 token 只保留 hash；过期清理必须不破坏审计关联。
- 已撤销 revision、chunk 和 embedding 默认保留，以便历史引用和对账；删除需要独立 retention 配置和审计。
- MinIO 孤儿对象按 source/revision/hash、创建时间和数据库登记状态清理；清理前必须确认无 revision 关联。
- 诊断附件默认短期保留，删除或撤销前记录审计；未经许可的原始资料不进入公开报告。附件首版仅支持受控文本配置/日志，不自动进入知识库或 Agent 上下文。

## 必须自动化验证

1. 任何事务回滚都不留下半条 Agent、工具、引用、工单、事件或审计事实。
2. 同一幂等键相同参数返回首次结果哈希；参数变化返回 `idempotency_conflict`。
3. River 重复投递和 Worker 重启不产生重复索引 batch、引用或正式工单。
4. MinIO 上传成功但 PostgreSQL 回滚后能发现并清理 orphan 对象。
5. 原件哈希、revision、chunk 哈希、Embedding 模型或维度不一致时拒绝提交。
6. 撤销 revision 后不能生成新 citation；历史诊断仍能展示脱敏引用摘要。
7. 空库执行迁移、回滚和再次迁移结果一致；R5.1 迁移必须通过事务回滚、引用外键、撤销 revision 和幂等重放测试。
8. 结果反馈必须校验消息所有权与结果哈希；重复写入更新同一行，管理员聚合不泄露 actor 或正文。
9. 附件必须校验关联会话/工单的对象 ACL、大小、媒体类型、内容 SHA-256 和 River 任务状态；重复上传/重试不得生成第二条业务事实。
