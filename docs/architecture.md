# 系统架构

## 目标和边界

DevicePilot 是本机优先、可审计的开放桌面 3D 打印设备诊断 Agent。它把版本化资料、型号与固件隔离、混合检索、只读工具调用、安全审查、人工接管和工单确认连接成可复现闭环。系统不执行真实串口控制、G-code、固件刷写或自动维修，也不宣称厂商认证或生产 SLA。

在线生产链路已切换为薄 TypeScript Pi Runtime，Go 当前调用带有界会话状态与 evidence policy 的 v3 Agent 协议。Runtime 仍暂时保留 v2 兼容路由和解码，以支持旧契约测试；当前 Go 路径不会调用它，也不应把它当作新的生产契约。下线该兼容入口前必须先完成调用方盘点、迁移窗口和契约回归，不能仅凭仓库内没有 v2 调用就直接删除。系统不再按环境变量选择 Python 在线 Agent。迁移只替换 Agent harness，不迁移 Go 后端或 Python 文档处理能力；旧 PydanticAI endpoint、Runner 和 Python MCP Client 已从生产树删除，历史对照报告不属于可运行链路。

### 契约版本边界

仓库中的版本号按协议边界独立管理，而不是全局同步递增：公开 HTTP 使用 `/v1`；当前 Go 与 Pi 使用 `agent.request.v3` / `agent.result.v3` 和 `/internal/v3/agent/run`；Python 数据服务使用 `/internal/v1/documents/parse` 与 `/internal/v1/embeddings`；Go Knowledge MCP 使用 `knowledge.read.v1`。诊断结果的公开响应继续使用 `agent.result.v1` 结构，并可附带 `diagnostic-capability.v1` 与 `evidence-packet.v1` 的脱敏摘要。内部 Agent 升级不要求公开 API 升级，只有公开请求或响应发生不兼容变化时才新增 `/v2`；如需新增有界运行元数据，使用独立、向前兼容的数据库迁移，但不改变公开路由或跨进程职责。

## 当前运行时拓扑

```mermaid
flowchart LR
    U["用户 / 客服 / 工程师"] --> G["Go API 与业务控制面"]
    G --> DB["PostgreSQL + pgvector"]
    G --> M["MinIO\n知识原件 / 诊断附件"]
    W["Go River Worker"] --> DB
    W --> PY["Python AI Data Service"]
    PY --> D["Docling / BGE-M3"]
    G --> PI["TypeScript Pi Agent Runtime"]
    PI --> MCP["Go Knowledge MCP"]
    MCP --> G
    PI --> DS["DeepSeek / 本地 Fixture"]
```

调用方向保持单向：API 启动时先复核 manifest、R10/source snapshot、release dataset 和 `capability-runtime-release.v1` 的 `published` 声明；公开 HTTP、SSE 和 Worker 再进入 Go Application。Go 用版本化 `diagnostic-capability.v1` manifest 做型号/意图/固件范围门禁，再决定调用在线 Agent 或直接返回追问/handoff；Go 也负责生成并复核 `evidence-packet.v1` 摘要。能力意图是 Go 侧的封闭目录：manifest 只能引用同时具备显式匹配规则和显示名的 intent，未知 intent 在加载时失败；设备能力目录把服务端显示名连同机器标识投影给前端，前端不得自行推断 intent 语义。`GET /v1/devices/{deviceId}/diagnostic-capabilities` 只投影该 actor 可见设备的精确型号 `supported` 摘要，不能替代某轮诊断的固件、意图或证据判定。Pi Runtime 只能通过 `knowledge.read.v1` MCP 读取 Go 已授权的证据。TypeScript 和 Python 都不能直接连接业务数据库或写业务事实。

### R12/R13 质量与价值闭环

R12 在同一控制面上增加一条不改变在线职责的闭环：冻结的 `portfolio-quality.v1` 旅程调用 Go Application 与 Fixture Agent 形成质量/性能报告；真实抽样是单独、受治理的可选入口；在线诊断结果在 Go 持久化后生成 `messageId`/`resultHash`，用户反馈写入独立的 `diagnostic_outcomes`；管理员只读聚合计数。R13 进一步把报告绑定到已发布 release、manifest、来源/审核/Embedding 快照、工具注册表、迁移目录和报告自身哈希，并且只向管理员投影低敏摘要。质量评测、运行性能和用户结果是三类独立证据，不能互相替代。反馈不会反向改变知识、能力 manifest、来源 registry、评测集或发布声明。

```text
published capability + evidence packet
        ↓
frozen journeys / fixture scorecard ── optional guarded real sample
        ↓
diagnostic result (Go messageId + resultHash)
        ↓
user outcome (resolved | still_investigating | needs_handoff)
        ↓
admin aggregate (manifest/capability/status/evidence/outcome only)
```

## 进程职责

### Go 业务控制面

Go 是唯一业务写入者，负责身份、RBAC、设备与型号解析、能力范围门禁、诊断会话、工单状态机、协作、幂等、审计、资料来源与 revision、引用复核、危险步骤硬门禁、分页和 SSE 补偿。模型输出只是候选结果；正式工单只能经 Go 的一次性确认接口创建。能力状态为 `needs_clarification` 时只保存结构化追问，`boundary` 时直接安全接管；`supported` 也必须通过引用充分性和冲突复核后才能保留受控建议。

### TypeScript Pi Agent Runtime

Pi Runtime 负责在线单 Agent loop、Provider、内存会话、工具事件和结构化候选输出。普通验收使用确定性本地 Fixture，真实 Provider 只在显式质量命令中启用。它只接收 Go 已解析的 capability/session/evidence policy，不能自行扩大资料范围、调用额外工具或写业务事实。Runtime 不连接 PostgreSQL、MinIO、Redis，不执行 Shell、文件操作或任意网络工具，不持久化业务会话和 Provider 凭据；Pi→MCP 与 Go→Pi 均只接受无凭据、无查询参数的本机 HTTP 服务地址。

多 Agent 不是当前运行时能力。只有 ADR 0011 的冻结复杂集收益、安全门禁和独立 ADR 同时成立后，才可把 Team 作为一个单独实验立项；它不属于当前拓扑、时序、质量结论或对外承诺。

Pi 是唯一在线生产入口。运行时共享请求的硬截止时间，每个工具 turn 最多一次真实 MCP 调用，并把取消信号传递到 Provider、Pi Session 和 MCP Client。生产回滚使用上一版发布物或部署镜像，不保留进程内双运行时分支。

### Python AI Data Service

Python 负责 Docling 解析、离线 BGE-M3 Embedding 和评测数据处理。Go Worker 使用短时预签名 URL 调用它，随后由 Go 校验原件哈希、chunk、页码、向量维度、模型版本和资料适用范围。Python 的下载器只接受 `AI_OBJECT_URL_ALLOWED_HOSTS` 中登记的精确主机，禁用重定向与环境代理，且受 64 MiB 流式上限约束；该服务不提供 Agent endpoint、MCP Client 或在线 Provider。历史 PydanticAI 结果只在脱敏报告中作为实现标签保留。

### Knowledge MCP

Go MCP Server 只提供七个 `knowledge.read.v1` 工具。它负责 Bearer 身份绑定、actor 与对象权限、截止时间、结果裁剪、资料过滤、citation、读取审计、Origin、外发许可、每 actor 并发和批量响应预算。主迁移期保留当前实现；官方 Go MCP SDK 只有在独立黑盒兼容测试通过后才可替换协议层。

## 诊断时序

```mermaid
sequenceDiagram
    participant C as Client
    participant G as Go Control Plane
    participant P as Pi Runtime
    participant K as Knowledge MCP
    participant L as DeepSeek
    participant DB as PostgreSQL

    C->>G: 设备上下文 + 问题
    G->>DB: 鉴权、读取会话并预占幂等键
    G->>G: capability manifest 范围解析
    G->>P: supported → agent.request.v3
    P->>P: 单 Agent 在受控 evidence policy 内执行
    P->>K: 只读工具调用
    K->>G: 鉴权后的知识查询
    G->>DB: 型号过滤 + tsvector / pgvector
    DB-->>G: chunk、revision、citation
    G-->>K: 裁剪后的证据包
    K-->>P: structuredContent
    P->>L: 获准证据与结构化输出约束
    L-->>P: 引用索引和候选诊断
    P-->>G: agent.result.v3
    G->>DB: 再验引用、安全规则并原子持久化
    G-->>C: 诊断、结构化追问、人工接管或待确认工单草稿
```

模型不能自行构造完整 citation。Pi 只返回本轮证据包中的引用索引，本地代码重建完整引用，Go 再校验 revision、chunk、可见性、内容哈希和设备适用范围。证据不足、越权、超时、协议错误或未解决冲突触发安全接管。由 Pi 先对带合法引用的候选逐步净化，Go 再执行安全校验。Go 对仍拟作答且适用该守卫的请求复核跨设备冲突和契约篡改，再决定是否允许生成待确认草稿。详见 [实验 3](evaluations/exp3-deepseek-ablation-2026-12-01.md)。

## 模块与禁止依赖

- Domain 不依赖 HTTP、MCP、数据库、对象存储、模型供应商或 Agent 框架。
- Application 编排事务和端口；Adapters 负责协议与基础设施。
- Pi Runtime 禁用所有内置 Coding Tools、项目/用户扩展、Skills、Prompt、文件会话和凭据落盘。
- Agent、MCP、HTTP Handler 和附件任务处理器不得绕过 Application/Domain 写数据库。
- PostgreSQL + pgvector 是唯一数据库和向量检索方案；Redis、Qdrant 和 MySQL 不在当前架构中。
- 不保存思维链、完整 Prompt、完整工具正文、API Key 或用户会话 token。

## 技术选型与依赖控制

| 层 | 当前选择 | 边界 |
| --- | --- | --- |
| 业务后端 | Go、标准库、chi、pgx、goose、oapi-codegen | Go 负责业务规则、事务、鉴权、审计和写入；新增依赖必须说明标准库或现有组件为何不足 |
| 数据平面 | PostgreSQL、pgvector、`tsvector` | 业务事实、全文检索和向量检索保持单一数据平面，不引入 MySQL 或 Qdrant |
| 原件与任务 | MinIO、River | MinIO 保存版本化原件，River 使用 PostgreSQL 事务入队；Redis 不是默认依赖 |
| AI 数据服务 | Python 3.12、Docling、本地 BGE-M3、uv lockfile | 只做文档解析、Embedding 和离线评测，不提供在线 Agent 或 MCP Client |
| 在线 Agent | TypeScript、锁定版本 Pi SDK、官方 MCP Client | 只接入七个只读 `knowledge.read.v1` 工具，不访问 Shell、文件系统、数据库或任意网络 |
| 前端与契约 | React、Vite、Ant Design、TanStack Query、OpenAPI 3 | 前端只消费公开 API 和 SSE；生成类型不能反向成为业务契约来源 |
| 实时与观测 | SSE、Prometheus Go client、结构化日志 | 以 PostgreSQL 事件和 `Last-Event-ID` 补偿为事实；不以连接推送替代业务事实 |

模型、Embedding 设备、OCR 能力和服务地址由环境变量控制，但不能改变领域接口、引用格式或安全边界。依赖版本必须由 `go.mod`、`pyproject.toml`、`uv.lock`、前端 lockfile 和 Pi Runtime lockfile 固定；第三方许可证和外部资料边界统一记录在 `THIRD-PARTY-NOTICES.md` 及来源登记中。

当前不选择 MySQL、Qdrant、默认 Redis、多个 Agent 编排框架、任意 SQL 工具或真实打印机控制库。诊断附件与异步任务运营按 [ADR 0014](adr/0014-diagnostic-attachments-and-task-operations.md) 采用现有 MinIO、PostgreSQL 和 River；图片分析、附件自动外发、WebSocket 或多实例调度仍必须先有独立 ADR、故障降级定义和契约/安全回归证据。

## 一致性、降级与观测

诊断消息、Agent run、工具摘要、引用、审计和幂等结果在同一 PostgreSQL 事务中提交。调用 Pi 前，Go 另以 `diagnostic_idempotency_claims` 的短期、带 token 预占防止并发重放重复触发外部调用；完成或失败时按 token 释放，异常遗留仅在 2 分钟租约到期后才能被同键重试接管。Go 按失败类型降级至明确的错误、重试或人工接管。附件和知识源的业务记录与 River 任务同事务提交，MinIO 写入失败和数据库提交失败分别处理。数据库失败后尝试删除临时对象，崩溃遗留用离线对账处理，缺对象的附件任务可直接取消。详见 [数据库事务边界](database.md#事务边界) 与 [实验 2](evaluations/exp2-river-chaos-2026-11-30.md)。

`/healthz` 保持进程存活探针；包含依赖细节的 `/readyz` 与 Prometheus `/metrics` 只接受 TCP 回环客户端。当前本机原生交付不信任转发头；若未来需要平台代理探针或抓取，必须先定义独立监听器、网络 ACL 和代理信任边界，不能在应用层直接放开来源判断。OrbStack Fixture 通过 Go、Pi 与静态网关共享网络命名空间维持回环通信，网关只公开网页、进程存活探针和 `/api/v1/`。详见 [ADR 0016](adr/0016-local-orbstack-fixture.md)。公开部署前置研究见 [ADR 0015](adr/0015-public-deployment-prerequisites.md)，在该 ADR 被接受并补齐真实环境证据前，不改变本机监听和信任模型。

Go 生成并贯穿 `trace_id` 与 `agent_run_id`。观测只记录 runtime、route、角色、工具名、参数哈希、引用数、错误类、耗时、Token、估算费用、单次运行内缓存命中数和最终结果哈希；HTTP 还导出只含有限枚举的诊断能力状态、证据状态、是否 handoff、Agent 阶段耗时和实际远程工具执行计数，不包含用户、设备、会话、问题、引用或模型正文。历史 R10 与严格 DeepSeek 报告仍按各自冻结数据集解释，不外推为生产准确率。
