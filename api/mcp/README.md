# Knowledge MCP 契约

## 边界和版本

首版只提供 `knowledge.read.v1` 只读工具，不实现 Work Order MCP。MCP 是工具协议和边界，不替代 Go 内部 Service，也不允许模型直接连接 PostgreSQL、MinIO、任意网络地址或工单写入接口。

MCP Server 由 Go 适配层提供，当前在线客户端是 TypeScript Pi Runtime 中锁定版本的官方 MCP Client。每次调用仍由 Go 完成身份、对象权限、参数长度、查询超时、结果裁剪和读取审计。当前 Go 适配器默认关闭；只有显式设置 `MCP_ENABLED=true` 且具备知识依赖时才挂载 `/internal/mcp`。

主 Agent 迁移期不替换 Go MCP Server。当前适配器还承担 Origin、外发资料授权、每 actor 并发、batch 时长与累计响应上限；官方 Go MCP SDK 只有在独立黑盒兼容测试覆盖这些行为后才可等价替换协议层。`knowledge.read.v1` 的工具语义、权限和结果 envelope 不因客户端迁移而改变。

公开 OpenAPI 不包含该内部路径。未显式启用时 `/internal/mcp` 不挂载（通常返回 404）；启用但知识依赖不可用时才返回相应的 `knowledge_not_ready`/依赖错误。不能用空的“成功结果”伪造知识能力。

## 通用调用和返回

每个工具请求都带：

```json
{
  "schema_version": "knowledge.read.v1",
  "tool_call_id": "uuid",
  "actor_id": "uuid",
  "query_deadline": "2026-08-02T12:00:00Z"
}
```

成功结果都带：

```json
{
  "schema_version": "knowledge.read.v1",
  "tool_call_id": "uuid",
  "retrieved_at": "2026-08-02T12:00:00Z",
  "items": [],
  "citations": [],
  "access_filter": "owner_and_visibility",
  "truncated": false
}
```

## Go 传输适配器

当前实现选择单一 `POST /internal/mcp` 入口，接收 JSON-RPC 2.0 的 `initialize`、`ping`、`tools/list`、`tools/call` 和通知；支持单条消息与批量消息，不提供 GET/SSE。每个请求都要求 `Authorization: Bearer <session-token>`，`tools/call` 内的 `actor_id` 必须与 Go 会话身份一致；请求体上限为 1 MiB，查询 deadline 和工具预算由 Go 取较早者。HTTP `Origin` 只有在 `MCP_ALLOWED_ORIGINS` 中显式登记时才允许，未提供 Origin 的本机服务请求不受此项影响。

外发模式是内部质量评测专用边界，不是公开 API。请求必须同时带 `X-DevicePilot-External-Egress: approved-sources` 和与服务端配置完全一致的 `X-Internal-Shared-Secret`；缺失、错误或模式值不匹配时返回 `403`，不能回退到普通检索。外发检索允许两类资料：显式标记 `allow_external_processing=true` 的 `active/approved` revision，或通过 `knowledge-egress.v1` 目录例外的资料（已登记且未 retired 的型号、brand/model 一致、source 为 `public/approved`，并且 source/revision/chunk 具备具体型号范围）。通配符、空范围、未绑定型号、内部/私有/待审核资料均拒绝外发；`search_approved_cases` 在该模式下始终返回空结果。外发质量夹具可以显式传入 `firmware_family`，但仍受来源 manifest 的固件族、revision、品牌/型号范围和 citation 白名单约束；普通业务调用不使用该内部断言。返回 citation 的 `external_processing_approved` 表示本次请求的有效外发授权，不仅是来源清单的原始布尔值。

适配器只调用现有 `KnowledgeTools`，不会新增数据库路径、对象下载路径或写入工具。调用结果使用 MCP `structuredContent` 携带本节定义的 `knowledge.read.v1` envelope；完整引用字段和对象权限仍由 Go Application/Store 决定。

## Agent Client

在线客户端使用 `services/agent-runtime/` 中锁定版本的官方 MCP TypeScript SDK。它只接受配置注入的 `/internal/mcp` endpoint、调用方提供的 Go session token 和 actor UUID；工具方法不能修改 endpoint，也不接受任意 URL、文件路径、SQL 或 Shell 参数。Python 不再提供第二套在线 MCP Client。

Client 首次使用时依次调用 `initialize` 和 `tools/list`，严格确认协商版本、七个工具、`readOnlyHint=true`、`destructiveHint=false`、`additionalProperties=false`。Runtime 还必须确认活动 Agent 工具集合与这七个工具完全相等，任何 Pi 内置 Coding Tool 或额外扩展工具都会使 readiness 失败。工具调用自动附带 `schema_version`、`tool_call_id`、`actor_id` 和预算内的 `query_deadline`，固定使用 Bearer 身份和 MCP 协议头。

Client 将 JSON-RPC、HTTP 和 `structuredContent` 错误归一为 `validation_error`、`unauthorized`、`forbidden`、`not_found`、`empty_result`、`revision_conflict`、`timeout`、`dependency_unavailable`、`knowledge_not_ready` 或 `protocol_error`。只有只读超时和依赖不可用允许一次相同请求重试；它不会记录 token、完整查询或响应正文。响应大小分别遵守设备 8 KiB、故障码 16 KiB、章节 32 KiB、检索/案例 64 KiB 限制。

引用至少包含 `source_id`、document/revision/chunk ID、revision、标题、章节、页码、内容哈希、来源 URL、许可证、适用型号、`applicable_firmware_families` 和 `applicable_firmware_versions`。内部 object key 不返回给 Agent；跨品牌或跨固件引用必须在 Go 侧过滤并校验。

## 工具 Schema

以下是可直接注册到 MCP Server 的输入 JSON Schema。实现必须使用 `additionalProperties: false`，通用调用字段与工具专属字段合并后再校验；服务端还要执行同样的 Go Domain 规则，不能只信任 Python 的 Pydantic 校验。

### `get_device_context` 输入 Schema

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["device_id"],
  "properties": {
    "device_id": {"type": "string", "format": "uuid"}
  }
}
```

### `get_device_context`

输入：

```json
{
  "device_id": "uuid"
}
```

限制：只允许当前用户、关联客服/工程师或管理员访问；不存在和不可见统一为 `not_found`。输出只包含品牌、型号、序列号脱敏值、保修状态（如有）和用户备注摘要，不返回其他设备。

### `lookup_fault_code`

输入 Schema：

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["brand", "model", "code"],
  "properties": {
    "brand": {"type": "string", "minLength": 1, "maxLength": 120},
    "model": {"type": "string", "minLength": 1, "maxLength": 120},
    "code": {"type": "string", "minLength": 1, "maxLength": 120},
    "revision": {"type": "string", "minLength": 1, "maxLength": 160}
  }
}
```

输入：

```json
{
  "brand": "Creality",
  "model": "Ender-3 V2",
  "code": "MINTEMP",
  "revision": "optional"
}
```

限制：品牌、型号各不超过 120 字符，错误码不超过 120 字符；只返回已审核、适用型号和 active revision 的条目。没有精确结果时返回 `empty_result`，不能用泛化结果冒充精确错误码。

### `search_knowledge`

输入 Schema：

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["query", "top_k"],
  "properties": {
    "query": {"type": "string", "minLength": 1, "maxLength": 6000},
    "brand": {"type": "string", "maxLength": 120},
    "model": {"type": "string", "maxLength": 160},
    "document_type": {"type": "string", "enum": ["manual", "configuration", "fault_code", "faq", "safety", "case", "image"]},
    "fault_code": {"type": "string", "maxLength": 120},
    "revision": {"type": "string", "maxLength": 160},
    "firmware_family": {"type": "string", "enum": ["marlin", "klipper", "prusa_buddy", "reprap_firmware"]},
    "top_k": {"type": "integer", "minimum": 1, "maximum": 10}
  }
}
```

输入：

```json
{
  "query": "打印十分钟后停止并出现温度错误",
  "brand": "Creality",
  "model": "Ender-3 V2",
  "document_type": "manual",
  "fault_code": "",
  "top_k": 5
}
```

限制：查询最多 6,000 字符，`top_k` 为 1—10；先执行品牌/型号/版本/可见性过滤，再走 PostgreSQL `tsvector` 和 pgvector 双路召回，使用 RRF 合并去重。返回结果必须可回到真实 chunk 和 revision。

### `get_document_section`

输入 Schema：

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["revision_id", "section"],
  "properties": {
    "revision_id": {"type": "string", "format": "uuid"},
    "section": {"type": "string", "minLength": 1, "maxLength": 300},
    "page": {"type": "integer", "minimum": 1, "maximum": 100000}
  }
}
```

输入：

```json
{
  "revision_id": "uuid",
  "section": "Thermal Protection",
  "page": 12
}
```

限制：revision 必须存在、未撤销且当前身份可访问；页码为正整数；只返回该章节和页码范围内的文本，不接受本地文件路径或对象 key。

### `search_approved_cases`

输入 Schema：

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "type": "object",
  "additionalProperties": false,
  "required": ["symptoms", "top_k"],
  "properties": {
    "symptoms": {"type": "string", "minLength": 1, "maxLength": 6000},
    "brand": {"type": "string", "maxLength": 120},
    "model": {"type": "string", "maxLength": 160},
    "fault_code": {"type": "string", "maxLength": 120},
    "top_k": {"type": "integer", "minimum": 1, "maximum": 10}
  }
}
```

输入：

```json
{
  "symptoms": "打印中途停止",
  "brand": "Creality",
  "model": "Ender-3 V2",
  "fault_code": "",
  "top_k": 5
}
```

限制：只返回 `approved_case`；工单原文、用户身份、客服备注和未审核案例不可见。案例中的结论仍标记为历史案例，不得自动推断当前用户设备事实。

### `resolve_device_model`

输入：`brand` 和 `model`，长度分别不超过 120 和 160 字符。输出包含 `resolved`、`ambiguous` 或 `unresolved` 状态及候选型号的规范 ID、型号族、固件生态和覆盖等级。解析是安全边界：`ambiguous` 或 `unresolved` 不能被 Agent 当作已确认型号，必须继续澄清或转人工。

### `list_supported_models`

输入可以按 `category`、`brand`、`family` 过滤，`limit` 为 1—100；`include_planned` 默认 false。输出只包含当前目录记录及 `coverage_level`/`status`，`planned` 和 `reference_only` 不能伪装成 active 的完整诊断能力。该工具不读取知识正文，也不返回任意文件路径。

## 工具执行预算

| 工具 | 超时 | 最大返回 | 空结果 | 版本/依赖失败 |
| --- | ---: | ---: | --- | --- |
| `get_device_context` | 1 秒 | 8 KiB | `not_found` | 不重试；权限或数据库失败记录审计 |
| `lookup_fault_code` | 2 秒 | 16 KiB | `empty_result` | revision 不一致返回 `revision_conflict` |
| `search_knowledge` | 4 秒 | 64 KiB | `empty_result` | pgvector/tsvector 不可用返回 `dependency_unavailable` |
| `get_document_section` | 2 秒 | 32 KiB | `not_found` | 撤销或型号不适用返回 `revision_conflict` |
| `search_approved_cases` | 4 秒 | 64 KiB | `empty_result` | 未审核或脱敏失败不得返回；依赖失败转人工 |
| `resolve_device_model` | 1 秒 | 16 KiB | `empty_result` | 目录不可用转人工；歧义不得自动诊断 |
| `list_supported_models` | 2 秒 | 32 KiB | `empty_result` | 目录不可用转人工；planned 需显式请求 |

返回超过上限时只允许服务端裁剪并将 `truncated` 设为 `true`；不能把截断内容标记为完整证据。Python 侧只对只读查询做一次相同请求哈希的重试，Go 侧最终决定是否允许重试和是否转人工。

## 错误协议

| 错误 | 含义 | Agent 行为 |
| --- | --- | --- |
| `validation_error` | 字段、长度、枚举或 Schema 错误 | 不重试，修正参数 |
| `unauthorized` | 无有效身份 | 终止 run |
| `forbidden` | 当前身份无权访问对象 | 不重试并审计 |
| `not_found` | 不存在或不可见 | 请求补充信息 |
| `empty_result` | 没有可靠结果 | 降低置信度或转人工 |
| `revision_conflict` | revision 撤销、型号不适用或来源冲突 | 转人工 |
| `timeout` | 查询超过工具预算 | 只读查询重试一次 |
| `dependency_unavailable` | PostgreSQL/MinIO/检索不可用 | 保留人工工单路径 |
| `knowledge_not_ready` | MCP transport 尚未启用 | 转人工，不伪造结果 |

## 权限和审计

工具调用前必须执行对象 ACL、source visibility、review status、revision status 和适用型号检查。调用后写入工具名、版本、参数摘要哈希、结果摘要、引用 IDs、错误类、耗时、actor/run/tool_call ID。

不得记录完整用户原文、完整附件、token、密钥、系统提示词或模型思维过程。

## 测试门禁

- 每个工具都有 JSON Schema 正例、未知字段、空值、超长值和非法枚举测试；
- customer 访问其他用户设备、private source 和未审核 case 必须失败；
- 撤销 revision、型号不匹配和 citation 缺失必须失败；
- timeout、dependency unavailable、MCP 未启用和重复调用可安全处理；
- MCP 工具不存在任何提交工单、状态变更、分配工程师或任意 SQL 路径；
- Agent Client 只依赖 MCP 契约，不直接连接业务数据库；迁移期 Python Client 同样受此约束。

成功的 `search_knowledge` 与 `lookup_fault_code` 结果可返回 `structuredContent.retrieval`，字段 `mode` 为 `hybrid`、`text_only` 或 `text_fallback`。`fallbackReasons` 仅客服和管理员可见，值为固定编码错误码。MCP 搜索失败与空结果继续使用现有错误封套。
