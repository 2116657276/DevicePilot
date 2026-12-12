# API、内部服务与 MCP 契约

当前公开 HTTP 已实现健康检查、Prometheus 指标、认证、设备、设备诊断能力目录、诊断创建/消息/结果反馈、诊断历史、受控文本附件、管理员知识库来源管理、管理员质量快照、release provenance 与结果聚合、异步任务低敏查询/重试、工单列表/确认/事件/状态转移，以及诊断和工单的 SSE 恢复。R4 Agent 通过内部 endpoint 联调，不加入公开 OpenAPI。R8.2 的工单实时通道使用有限时长 SSE、`Last-Event-ID` 和事件列表轮询补偿；不引入 WebSocket。R5.4 的统一 Problem、列表包装、指标和登录限流已完成。附件与任务运营的范围以 [ADR 0014](adr/0014-diagnostic-attachments-and-task-operations.md) 为准。

## 契约优先和版本规则

`api/openapi.yaml` 是外部 HTTP 契约的唯一来源。任何公开接口变化必须先修改 OpenAPI，再运行 oapi-codegen，最后实现 handler、Application 用例和测试。当前 API 版本为 `/v1`；破坏性变化必须新增版本或经过兼容期，不能静默复用字段含义。

版本只在所属契约内递进，不使用一套覆盖全仓库的统一版本号：

| 契约 | 当前版本 | 作用范围 |
| --- | --- | --- |
| 公开 HTTP | `/v1` | 浏览器、客户端和外部调用方可见的请求与响应 |
| Go ↔ Pi Agent | `agent.request.v3` / `agent.result.v3`，入口为 `/internal/v3/agent/run` | 当前在线 TypeScript Pi Runtime 的跨进程协议；Runtime 保留 v2 解码兼容，仅供旧契约测试 |
| Go ↔ Python 数据服务 | `/internal/v1/documents/parse`、`/internal/v1/embeddings` | Docling 解析和 Embedding 窄服务，不承载在线 Agent |
| Go Knowledge MCP | `knowledge.read.v1` | Pi 只能使用的只读知识工具注册表与结果契约 |

这些版本独立演进：内部 Agent 协议升级不要求公开 `/v1` 升级；只有公开请求或响应发生不兼容变化时，才新增 `/v2`，并先更新 `api/openapi.yaml`。内部端点和 MCP 工具契约不属于公开 OpenAPI 路由。

业务错误和生成路由层拒绝的路径/header/query 绑定错误统一使用 `Problem` 结构。示例结构为：

```json
{
  "type": "about:blank",
  "title": "Conflict",
  "status": 409,
  "code": "idempotency_conflict",
  "detail": "幂等键已绑定到不同请求",
  "traceId": "trace-..."
}
```

`detail` 面向用户，不得泄露 SQL、token、内部提示词、对象存储密钥或完整供应商响应。

## 认证和角色

除健康检查、注册和登录外，所有 `/v1` 接口要求 `Authorization: Bearer <opaque-session-token>`。Go 中间件先验证会话，再由 Application 执行对象级权限；OpenAPI 中的 bearer 认证不替代角色检查。

| 角色 | 允许的主要操作 |
| --- | --- |
| `customer` | 管理自己的设备、诊断会话、草稿确认、查看自己的工单和事件 |
| `support_agent` | 查看分配范围内的设备/会话，接管会话，确认或推进允许的工单状态 |
| `technician` | 查看关联工单，记录处理结果，推进维修状态 |
| `admin` | 用户、来源、文档 revision、索引任务、脱敏质量快照和系统演示数据维护 |

当前身份无法区分“资源不存在”和“资源不可见”时，统一返回 `404 not_found`。

## 外部 HTTP 接口

### 健康和认证

| 方法 | 路径 | 角色 | 成功响应 |
| --- | --- | --- | --- |
| `GET` | `/healthz` | 无 | `200 HealthStatus`，只表示进程存活 |
| `GET` | `/readyz` | 无会话、仅 TCP 回环客户端 | `200/503 ReadinessStatus`，报告 `database`、`vector`、`storage`、`agent`、`task_queue` 状态；非回环客户端统一 `404` |
| `POST` | `/v1/auth/register` | 无 | `201 User` |
| `POST` | `/v1/auth/login` | 无 | `200 LoginResponse`，返回短期 opaque token |
| `POST` | `/v1/auth/logout` | 已登录 | `204`，撤销当前 token |

注册密码最少 12 个字符，展示名 1—80 个字符；登录失败统一返回 `401 unauthorized`，不提示邮箱是否存在。

### 设备和诊断

| 方法 | 路径 | 角色 | 幂等 |
| --- | --- | --- | --- |
| `GET` | `/v1/devices` | 已登录 | 否，使用 `pageSize`/`cursor` |
| `POST` | `/v1/devices` | 已登录 | 由设备唯一约束保护 |
| `GET` | `/v1/devices/{deviceId}/diagnostic-capabilities` | 已登录且设备可见 | 否，只返回公开的已发布能力摘要 |
| `POST` | `/v1/diagnostic-sessions` | 已登录 | 否 |
| `POST` | `/v1/diagnostic-sessions/{sessionId}/messages` | 已登录 | 必须 `Idempotency-Key` |
| `POST` | `/v1/diagnostic-sessions/{sessionId}/attachments` | 已登录且会话可见 | 必须 `Idempotency-Key`，multipart |
| `GET` | `/v1/diagnostic-sessions/{sessionId}/attachments` | 已登录且会话可见 | 否，使用 `pageSize`/`cursor` |
| `GET` | `/v1/diagnostic-attachments/{attachmentId}` | 上传者或关联对象可见 | 否 |
| `GET` | `/v1/diagnostic-attachments/{attachmentId}/download` | 上传者或关联对象可见 | 短期预签名 URL |
| `PUT` | `/v1/diagnostic-messages/{messageId}/outcome` | 消息所属用户 | 幂等更新当前三态结果 |

`GET /v1/diagnostic-sessions/{sessionId}` 返回会话、按持久 `sequence` 排序的诊断消息、引用摘要、当前草稿摘要和 `nextCursor`。可用 `afterSequence` 请求增量历史；一次性确认 token 永不出现在历史和 SSE 响应中。它用于前端刷新和 SSE 断线恢复，不返回隐藏提示词。

`PUT /v1/diagnostic-messages/{messageId}/outcome` 的请求只有 `outcome`：`resolved`、`still_investigating` 或 `needs_handoff`。Go 先验证消息可见性和所属用户，再以消息的持久 `resultHash` 写入/更新 `diagnostic_outcomes`；重复提交同一或新的三态都不创建第二条业务事实，但每次更正保留审计。成功响应为 `DiagnosticOutcomeFeedback`，不返回问题、回答、用户或引用正文。

设备型号、品牌、序列号和备注均有长度限制；诊断消息限制 6,000 字符。设备响应可以包含由 Go 目录解析出的可选 `productModelId`，但历史自由文本设备允许为空。`GET /v1/devices/{deviceId}/diagnostic-capabilities` 先执行现有对象级可见性校验，再按品牌与精确型号投影当前 manifest 中的 `supported` 条目，按 manifest 顺序返回 `capabilityId`、机器可读的 `intent`、服务端受控的中文 `intentLabel`、`firmwareFamily`、`knowledgeLayer` 和 `riskLevel`；客户端不得根据 `intent` 自行推断显示名或能力范围。不可见设备统一返回 `404 not_found`。目录不返回来源正文、候选条目、evidence policy 或本轮诊断结论，也不保证用户当前问题、固件或证据足以进入 Agent。附件只接受 ADR 0014 规定的受控文本类型和大小；消息的 `attachmentIds` 必须来自同一会话、属于当前 actor 可见范围且已进入 `ready` 状态。附件正文不会自动注入 Agent、知识库或外部 Provider。Agent 不可直接调用上述公开 HTTP 接口。

### 工单

| 方法 | 路径 | 角色 | 幂等 |
| --- | --- | --- | --- |
| `GET` | `/v1/work-orders` | 已登录 | 否，使用 `pageSize`/`cursor`；支持 `queue=all|mine|unassigned`、`status`、`priority`、`assigneeId` 筛选，并返回匹配范围摘要 |
| `POST` | `/v1/work-orders/{workOrderId}/confirm` | `customer`/`support_agent`/`admin` | 必须 |
| `POST` | `/v1/work-orders/{workOrderId}/attachments` | 关联用户/客服/工程师/admin | 必须 `Idempotency-Key`，multipart |
| `GET` | `/v1/work-orders/{workOrderId}/attachments` | 关联用户/客服/工程师/admin | 否，使用 `pageSize`/`cursor` |
| `GET` | `/v1/work-orders/{workOrderId}/events?afterSequence=...&limit=...` | 关联用户/客服/工程师/admin | 否，使用数值游标 |
| `GET` | `/v1/realtime/work-orders?workOrderId=...` | 关联用户/客服/工程师/admin | 只读 SSE |
| `POST` | `/v1/work-orders/{workOrderId}/transition` | 按状态和角色 | 必须 |

正式工单唯一创建入口是 `confirm`。请求必须包含草稿哈希、一次性确认 token 和 `Idempotency-Key`。token 过期、已消费、草稿哈希变化或操作者无权访问时不得写入工单。

状态转移只能使用 Go Domain 允许的转移；成功时同一事务写入当前状态、事件、审计和幂等结果。

客服队列是只读的服务端分页视图，不新增业务事实或独立队列存储。`summary` 统计当前筛选范围内的工单总数、活跃数、紧急数和未分派数；默认 `sort=recent` 使用 `createdAt + id` 稳定游标，`sort=priority` 使用优先级、`updatedAt` 和 ID 组成稳定游标。`support_agent`/`admin` 可以查看全部和未分派工单，`technician` 只能查看自身可见工单并使用 `mine` 查看已分派给自己的工单；客户不能使用工作人员队列筛选。

### 知识库管理员接口

这些接口在 R5.3 已启用。所有操作只允许 `admin`，缺少 MinIO、River 或 PostgreSQL 依赖时返回 `503 dependency_unavailable`，不把上传失败伪装为登记成功。

| 方法 | 路径 | 角色 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/v1/knowledge/sources` | `admin` | 分页查询来源 |
| `POST` | `/v1/knowledge/sources` | `admin` | multipart 上传原件和 JSON manifest，返回 `202 KnowledgeRevision` |
| `GET` | `/v1/knowledge/sources/{sourceId}` | `admin` | 查询来源和 revision 摘要 |
| `GET` | `/v1/knowledge/revisions/{revisionId}` | `admin` | 查询 revision 状态、失败原因和索引批次 |
| `POST` | `/v1/knowledge/revisions/{revisionId}/retry` | `admin` | 幂等地重新投递失败任务 |
| `POST` | `/v1/knowledge/revisions/{revisionId}/revoke` | `admin` | 撤销活动 revision，停止新检索 |

上传限制：单文件最多 64 MiB，manifest JSON 最多 1 MiB；仅允许 `application/pdf`、HTML、Markdown、纯文本、INI、YAML 与 C/C++ 配置文本的受控媒体类型。manifest 必须使用该集合中的规范媒体类型值，不接受 `charset` 等参数。该集合是 Go 摄取入口与 Python Docling 解析器共同支持的交集；DOCX、JSON、图片、压缩包、固件和未知类型均在登记前拒绝，文件名不参与对象路径。manifest 必须包含 source/revision、canonical URL、许可证、用途、文件媒体类型、SHA-256、适用型号和外发开关。Go 先上传 MinIO 并校验 SHA-256，再在一个 PostgreSQL 事务中登记 source/revision 和 River 任务。数据库事务失败时保留可回收的孤儿对象，不执行隐式索引。

来源列表和详情只返回可展示的治理元数据：适用品牌、型号、固件族/版本、知识层级、许可证、terms、内容哈希、审核状态、外发开关、审核人、审核时间和 notes。它们不返回原始正文、chunk、评测问题、模型响应、会话令牌或报告文件路径。

### 异步任务运营接口

这些接口只允许 `admin`，复用 River 的任务事实，不新增任务数据库。响应仅包含允许展示的 `id`、`kind`、`state`、尝试次数、时间、有限错误分类和是否可重试，不返回任务参数、附件正文、用户问题、Prompt、模型响应或密钥。

| 方法 | 路径 | 角色 | 说明 |
| --- | --- | --- | --- |
| `GET` | `/v1/admin/tasks` | `admin` | 按 `kind`、`state`、`pageSize`、`beforeId` 查询低敏任务 |
| `GET` | `/v1/admin/tasks/{taskId}` | `admin` | 查询单个任务的低敏详情 |
| `POST` | `/v1/admin/tasks/{taskId}/retry` | `admin` | 仅允许失败且属于可重试种类的任务；必须 `Idempotency-Key` |

### 质量概览（管理员只读）

`GET /v1/quality/overview` 只允许 `admin` 读取。它从 `QUALITY_REPORTS_DIR` 下固定白名单中的最新可解析、脱敏报告生成当前 R10 摘要、R10 v4 coverage queue、RRF、Sovol PDF 和严格真实 Agent 的摘要；请求不接受目录、文件名或运行 ID 参数，也不会触发评测、Docling 或外部模型调用。若 v4 报告与队列均可解析，R10 摘要使用 v4；若队列损坏或缺失，R10 摘要回退至最新可解析的 v3，coverage queue 明确标记为 unavailable。

每个报告组独立返回 `available` 或 `unavailable` 状态。目录缺失、报告损坏或不存在时，接口保留其他可用组并如实标记该组不可用，而不是以旧报告或成功状态替代。响应仅包含状态、时间、计数、门禁和性能切片，不包含原始资料正文、chunk、评测问题、模型输出、报告路径、会话令牌或任何外发许可凭据。

R12/R13 的 `portfolio` 分组只来自固定、版本化、可解析的 `portfolio-quality.v1` 报告。它只返回冻结旅程的聚合质量/性能字段，以及 `releaseId`、`manifestId`、`sourceSnapshot`、`toolRegistryVersion` 和 `reportHash` 等脱敏 provenance 摘要。`reportHash` 是不含自身字段的报告 payload SHA-256，不是报告正文、文件路径或下载凭据；字段缺失时旧报告仍可读。`GET /v1/quality/diagnostic-outcomes` 同样仅允许 `admin`，返回 `DiagnosticOutcomeSummary` 的反馈总量、三态计数、复核候选数、按能力/能力状态/证据状态的 bucket 以及 `observational` 标记。该接口不返回 actor、时间、message、问题、回答、维修文本或引用正文；样本不足不作质量结论。

`GET /v1/quality/release-provenance` 只允许 `admin` 读取启动时已校验的活动 capability release。响应包含 release、manifest、评测 case 集、来源/审核/Embedding 快照、运行时和 tool registry 版本，以及每个能力切片的范围、风险、评测 case 和 evidence 的 source/revision/chunk/hash 摘要；不返回资料正文、评测问题、Prompt、模型回答或审核凭据。`GET /v1/quality/repair-results` 只返回维修记录数量、当前工单状态分布、活跃/已解决/重新打开和部件使用计数，并带 `observational` 标记；不返回维修文本、actor 或具体工单。

发布溯源的 `knowledgeRuntime.snapshotStatus` 为 `legacy` 或 `active`。快照生效后带 `activeSnapshot`（包的 SHA-256）和 `embeddingVersion`。 `retrievalMode` 表示本进程配置的 `text_only` 或 `hybrid`。每次实际查询的降级状态见诊断响应 `retrieval`。快照暂存、激活和回退走本地管理员命令，发布溯源接口为只读。

### 请求与响应字段矩阵

| Endpoint | 必填请求字段 | 成功响应 | 主要限制 |
| --- | --- | --- | --- |
| 注册 | `email`、`password`、`displayName` | `User` | 密码至少 12 字符，展示名 1—80 字符 |
| 登录 | `email`、`password` | `LoginResponse` | 失败不区分账号是否存在；token 只在响应返回 |
| 创建设备 | `brand`、`model` | `Device` | 品牌/型号最多 120，序列号最多 160，备注最多 2,000 |
| 读取设备诊断能力目录 | 无 | `DeviceDiagnosticCapabilityList` | 仅可见设备；只含 exact-model `supported` 公共摘要，不是本轮诊断授权 |
| 创建诊断会话 | `deviceId` | `DiagnosticSession` | 设备必须对当前角色可见；首条问题必须通过消息接口提交，避免创建会话时携带未被执行或持久化的无效字段 |
| 发送诊断消息 | `content` | `DiagnosticResult` | 内容 1—6,000 字符；`attachmentIds` 最多 5 个，必须是同一会话的 ready 附件；必须带 `Idempotency-Key` |
| 上传诊断附件 | multipart `file` | `DiagnosticAttachment`（202） | 受控文本媒体类型；默认 ≤10 MiB；必须带 `Idempotency-Key` |
| 确认工单草稿 | `draftHash`、`confirmationToken` | `WorkOrder` | token 一次性、15 分钟有效；必须带 `Idempotency-Key` |
| 状态转移 | `toStatus`、`note` 可选 | `WorkOrder` | 只能使用领域状态机允许的目标状态；必须带 `Idempotency-Key` |
| 上传知识来源 | multipart `manifest`、`file` | `KnowledgeRevision`（202） | manifest ≤1 MiB，文件 ≤64 MiB；必须带 `Idempotency-Key` |
| 读取质量概览 | 无 | `QualityOverview` | 仅管理员；只返回固定报告分组的脱敏快照 |
| 读取 release 追溯 | 无 | `CapabilityReleaseOverview` | 仅管理员；只返回启动时已校验的版本/哈希/evidence 摘要 |
| 读取维修聚合 | 无 | `WorkOrderRepairSummary` | 仅管理员；只返回状态和数量统计 |
| 提交诊断结果反馈 | `outcome` | `DiagnosticOutcomeFeedback` | 仅消息所属用户；三态枚举；幂等更新 |
| 读取诊断结果聚合 | 无 | `DiagnosticOutcomeSummary` | 仅管理员；不返回用户/消息维度 |

`DiagnosticResult` 的必填字段为 `schemaVersion`、`summary`、`evidence`、`steps`、`risks`、`uncertainty`、`shouldEscalate` 和 `citations`；`schemaVersion` 固定为 `agent.result.v1`。Go 持久化成功后才填充可选 `messageId`，用于结果反馈；历史消息也可带已保存的 `outcomeFeedback` 摘要。`WorkOrderDraft` 只能包含设备/型号、故障描述、故障码、排查步骤、建议服务类型、优先级、附件引用和知识引用；附件引用必须已由 Go 校验为当前对象可见的 ready 附件，正式创建仍只接受 Go 确认接口。首次发送诊断消息的响应可以包含一次性确认 token，token 只用于紧接着的确认请求；历史、SSE 和同一幂等键的重放响应都会去除 token。若客户端丢失首次响应，应重新发起新的诊断幂等键，不应把历史或重放结果当作 token 恢复渠道。

响应还可以包含 `capability` 和 `evidenceAssessment` 两个可选摘要。前者使用 `diagnostic-capability.v1` 表示当前型号/问题/固件是 `supported`、`needs_clarification` 还是 `boundary`，后者使用 `evidence-packet.v1` 表示引用是否充分、缺失或冲突。两者都是 Go 控制面生成的脱敏状态，不是 Agent 自行声明的权限；它们由当前 `agent.request.v3` 的受控会话上下文和 evidence policy 消费，而不是由 Pi 自行扩大范围。

规范化型号解析和资料层级属于内部 `knowledge.read.v1` MCP 契约，不新增公开 HTTP endpoint。公开 API 只返回设备上已经绑定的 `productModelId`；模型目录的 `resolve_device_model`/`list_supported_models` 仍由 Go MCP 进行权限、状态和覆盖等级过滤。

### 分页和游标

设备、工单和知识来源列表统一使用：

```text
pageSize: 1—100，默认 20
cursor: 不透明字符串，默认空
```

响应使用：

```json
{
  "items": [],
  "nextCursor": ""
}
```

默认按 `created_at DESC, id DESC` 稳定排序；工单可用 `sort=priority` 按优先级、`updated_at` 和 ID 排序。客户端不能解析或自行构造 cursor。游标绑定资源类型和工单排序方式，跨设备、工单、排序模式和知识来源复用会返回 `validation_error`。工单事件使用 PostgreSQL `work_order_events.sequence`，列表请求的 `afterSequence` 必须不小于 0，`limit` 为 1—100（默认 50），响应为 `{events,nextSequence,hasMore}`。客户端保存 `nextSequence`，重复请求同一序列不会返回重复事件。

三类列表均返回 `{items,nextCursor}` 包装；`nextCursor` 为空表示没有下一页。

## 错误码和状态码

| HTTP | `code` | 含义 | 是否允许客户端重试 |
| ---: | --- | --- | --- |
| 400/422 | `validation_error` | JSON、字段、长度、格式或未知字段错误 | 修正后重试 |
| 401 | `unauthorized` | 会话缺失、过期或撤销 | 重新登录 |
| 403 | `forbidden` | 角色或对象权限不足 | 不重试 |
| 404 | `not_found` | 不存在或不可见 | 不重试 |
| 409 | `idempotency_conflict` | 同一幂等键对应不同请求 | 更换键并核对参数 |
| 409 | `idempotency_in_progress` | 同一诊断幂等键的首个请求仍在执行 | 等待 `Retry-After` 后使用同一键、相同参数重试 |
| 409 | `approval_already_consumed` | 一次性 token 已消费 | 查询首次结果 |
| 409 | `approval_expired` | token 已过期 | 重新生成草稿 |
| 409 | `invalid_state_transition` | 状态机禁止转移 | 刷新当前状态 |
| 409 | `conflict` | 唯一约束或版本冲突 | 按资源状态处理 |
| 429 | `rate_limited` | 登录、注册或诊断请求超过单进程资源限制 | 等待 `Retry-After` 后重试 |
| 503 | `dependency_unavailable` | PostgreSQL、MinIO、Python、MCP 或 River 暂不可用 | 仅按 Retry-After 或幂等规则重试 |

登录限流按客户端网络地址在 Go API 单进程内生效，默认每分钟 5 次，可由 `LOGIN_RATE_LIMIT_PER_MINUTE` 调整；注册默认每分钟 5 次（`REGISTRATION_RATE_LIMIT_PER_MINUTE`），同一 actor 的诊断默认每分钟 10 次且最多并发 2 个（`DIAGNOSTIC_RATE_LIMIT_PER_MINUTE`、`DIAGNOSTIC_CONCURRENCY_PER_ACTOR`）。这些限制不承诺多实例一致性，也不引入 Redis。

### 指标

`GET /metrics` 无需会话认证，但只接受 TCP 回环客户端；非回环客户端统一返回 `404`。当前本机运行面没有代理信任模型，服务不会读取 `X-Forwarded-For` 等可伪造头。指标只含固定低基数维度：`http_requests_total`、`http_request_duration_seconds`、`login_attempts_total` 和 `diagnostic_outcomes_total`；后者只在 Go 已校验并准备返回 `DiagnosticResult` 后记录 `capability_status`、`evidence_status` 和 `escalated` 三个有限枚举标签。标签不包含用户 ID、邮箱、设备/会话 ID、设备序列号、URL 查询参数、token、问题、引用、错误详情或模型输出。

## SSE 和 WebSocket

`GET /v1/realtime/diagnosis?sessionId=...` 使用 `text/event-stream`。连接先发送 `ready`，再按 `Last-Event-ID` 回放尚未确认的持久诊断消息；每条消息的 SSE `id` 等于诊断消息 `sequence`。历史接口的 `afterSequence` 是无 SSE 或断线后的补偿路径。诊断实时通道按以下事件类型传递已持久化或可安全展示的增量状态：

```text
ready
delta
tool_summary
diagnostic_result
handoff
error
done
```

事件只展示已经写入或即将写入的结果；客户端断线后必须从诊断消息接口或事件游标恢复，不能把收到 SSE 当作业务提交成功。

`GET /v1/realtime/work-orders?workOrderId=...` 使用 `text/event-stream`，要求 Bearer 会话和工单 ID。连接先发送 `ready`，再按 `Last-Event-ID` 回放 `work_order.event`；服务端以固定短周期读取事件表，并在有限时间后发送 `done`，客户端随后切换到事件列表轮询。SSE 只读、不是提交确认，也不是事实存储；对象不存在或不可见统一返回 `not_found`。WebSocket 仍未实现，未来若评估必须另行提交 ADR。

## 内部 Go↔Agent Runtime 契约

### Agent 请求和响应

在线入口为 TypeScript Pi Runtime 的 `POST /internal/v3/agent/run`，不加入公开 OpenAPI。Go 以 `X-Internal-Shared-Secret` 认证 Pi，并以单独的 `X-Agent-Session-Token` 传递 Go 为本轮签发的短期 opaque MCP 凭据。凭据绑定 actor、run、session、device、证据策略和硬截止时间。Go 在本轮结束时撤销凭据，取消或超时后拒绝继续出包。Pi 将凭据作为 MCP Bearer 使用，不写入请求体、日志或结果。跨进程 JSON 使用 `schemaVersion=agent.request.v3`、`agentRunId`、`sessionId`、`actorId`、经过权限过滤的设备上下文、用户问题、有界 `context`（轮次、已确认事实/意图/固件、能力状态和待补问题）、可选 `evidencePolicy`（manifest 与 source/revision/chunk/hash 选择器）、`toolRegistryVersion=knowledge.read.v1` 和截止时间。Python 服务不再提供 Agent endpoint。

响应固定为 `agent.result.v3`，包含结构化 `DiagnosticResult`、工具摘要、带来源与 chunk provenance 的引用、错误分类和不含自身字段的 canonical `resultHash`。用量中的 `toolCalls` 是实际 MCP 请求数，`cachedToolCalls` 是同一次运行内复用成功只读结果的次数，两者之和不得超过 `toolTurns`；Go 只持久化后者的聚合计数，不持久化缓存键或结果体。Agent 只能返回没有 Go 身份、状态、审批 token、草稿 hash 或已提交状态的 `WorkOrderDraft` 候选；Go 再校验 run/session/device 关系、哈希、字段长度、安全步骤、引用和草稿设备。不得返回思维过程、系统提示词、数据库凭据或完整内部日志。模型未配置返回 503；契约错误返回 422；所有失败都保留明确的人工接管路径。Runtime 仍可解码 v2 请求以运行旧契约测试，但当前 Go 不会走 `/internal/v2/agent/run`；旧 `/internal/v1/agent/run` 契约和 Python Runner 已从源码删除，历史报告只保留脱敏字段。

### `document.parse.v1`

`POST /internal/v1/documents/parse` 必须携带 `X-Internal-Shared-Secret`，使用短时对象 URL，不接受本地路径、数据库凭据或任意外部 URL。Go 校验响应中的 revision、原件哈希、chunk 哈希、模型版本、1024 维向量、未知字段和响应大小；Python 只返回候选中间表示，Go 负责最终落库和状态切换。

请求还必须携带登记来源中的 `fileMediaType`。Python 只把受控媒体类型映射为 Docling 可识别的文件名：`application/pdf` 使用 `.pdf`，HTML 使用 `.html`，Markdown 使用 `.md`，纯文本、INI、YAML、C/C++ 配置文本使用 `.txt`；DOCX、JSON、图片、ZIP、固件和未知类型直接拒绝。该字段只用于格式识别，不改变 Go 对来源哈希、许可证、适用型号和最终状态的控制。

```json
{
  "schemaVersion": "document.parse.v1",
  "revisionId": "00000000-0000-0000-0000-000000000000",
  "objectUrl": "https://storage.example.test/object",
  "contentSha256": "<64 lowercase hex>",
  "parserVersion": "docling-<fixed-version>",
  "language": "en",
  "fileMediaType": "text/markdown",
  "applicableModels": ["Ender-3 V2"],
  "licenseRegistered": true,
  "modelMatched": true,
  "allowExternalProcessing": false
}
```

### `text.embed.v1`

查询向量使用独立的内部窄契约，不加入公开 OpenAPI，也不允许 Python 连接业务数据库或对象存储。请求必须携带共享密钥，只接受一个文本，文本长度为 1—6,000 字符，未知字段拒绝：

```http
POST /internal/v1/embeddings
X-Internal-Shared-Secret: <secret>
Content-Type: application/json
```

```json
{
  "schemaVersion": "text.embed.v1",
  "text": "查询文本"
}
```

响应固定为 `BAAI/bge-m3` 兼容的 1,024 维归一化向量，并记录模型版本：

```json
{
  "schemaVersion": "text.embed.v1",
  "model": "BAAI/bge-m3",
  "modelVersion": "BAAI/bge-m3",
  "dimensions": 1024,
  "vector": [],
  "normalized": true
}
```

共享密钥错误返回 `401`，请求或响应不符合契约返回 `422`，模型未配置返回 `503`。Go HTTP adapter 会再次校验 schema、未知字段、模型名/版本、向量维度、有限值和归一化状态，并把超时映射为依赖错误。文本查询向量服务不可用时，Application 只降级为受限关键词检索；只有向量的查询不伪造关键词结果。

本地 Fixture 的单切块发布策略可在 `search_knowledge` 中同时指定 `chunk_id`、`source_id`、`revision`、品牌、型号及固件系列，且 `top_k=1`。此入口按切块身份取回已批准正文，沿用 Go 的可见性和设备范围过滤。Fixture 对照 selector 核验内容哈希，Go 在保存结果前再次核验。

### `text.embed.batch.v1`

离线语料装载调用 `POST /internal/v1/embeddings/batch`，使用相同的共享密钥。请求包含 `schemaVersion: "text.embed.batch.v1"` 和 `texts`，每批 1–16 个非空文本，每项最多 6,000 字符。响应包含同一 schema 版本及 `embeddings`，按请求顺序返回 `text.embed.v1` 向量对象。查询与装载共用同一个本地模型实例。

本地 Pi Fixture 的 `agent.result.v3` 可在通过引用门禁且用户明确要求拟稿时返回 `diagnostic.draftDescription`（1–400 字符）。Go 仅接收已配置为本地固定响应的候选，完成业务复核后签发待确认草稿。正式工单沿用公开确认接口。

## 幂等、超时和兼容性

服务端将 `Idempotency-Key` 与操作者、动作、对象和请求哈希绑定。诊断消息会先在 PostgreSQL 创建带随机 claim token 的短期预占，再调用 Pi；这样同一键同一请求在执行中返回 `409 idempotency_in_progress`（`Retry-After: 1`），不会重复发起 Agent/MCP 调用；完成后同一键返回已持久化、已脱敏的首次结果，同一键不同参数返回 `409 idempotency_conflict`。预占租约为 2 分钟，明显长于 30 秒 Agent 预算；进程异常后才允许同键安全重试。模型调用使用内部 run ID（跨进程字段为 `agentRunId`）和工具步数限制，不允许客户端无限重试。

新增字段必须可选或有默认值；删除字段先进入废弃期；错误 `code` 一旦发布不得复用。本次移除了从未执行或持久化的 `CreateDiagnosticSessionRequest.initialQuestion`；仍在使用该字段的 0.1 客户端必须改为先创建会话，再调用消息接口。所有契约变化必须更新 OpenAPI、生成代码、示例和契约测试。

## 查询降级与角色可见字段

诊断提交、历史和补录事件可包含 `result.retrieval`。`hybrid` 表示执行过带向量的查询，`text_only` 表示主动文本模式，`text_fallback` 表示本轮曾在编码故障后完成文本查询。本轮从未执行相关查询或历史记录没有该数据时，字段缺省。文本回退可以得到空结果，既有证据不足和接管字段继续决定下一步。

授权会话的用户、客服和管理员可读 `mode` 及文本回退说明。技术员沿用会话授权。`fallbackReasons` 仅客服和管理员可见，值为 `queue_timeout`、`queue_full`、`model_unavailable` 或 `dependency_unavailable`。因此同一结果在不同角色的响应可以有不同字段，历史和幂等重放保持对应角色口径一致。

管理员任务列表及详情用 `state`、`errorClass` 和 `retryable` 表示任务进度与失败类别。资料生效以活动发布溯源为准。快照版本和运行模式在快照能力交付后接入管理员发布溯源接口。
