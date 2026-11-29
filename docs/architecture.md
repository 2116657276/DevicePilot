# 系统架构

## 目标和边界

DeviceCopilot 是本机优先的模块化单体，用于演示可审计的 3D 打印设备诊断、资料治理和工单协作。Go 是唯一业务写入者；Python 是受限的 AI 与文档处理边车；PostgreSQL + pgvector 保存业务事实和检索索引；MinIO 保存版本化原件。系统不执行真实打印机串口控制、G-code、固件刷写或自动维修动作。

前端包含所有登录用户使用的诊断工作台、客服/工程师/管理员可见的最小客服队列，以及仅管理员可见的质量与资料控制台。客服队列是复用工单查询、对象 ACL 和稳定游标的只读运营视图，不引入独立队列基础设施；控制台只读取脱敏报告快照，不能触发评测、资料摄取或外发许可变更。当前产品目录含 12 个 active 型号；Ender-3 V2 为 full 演示切片，其余大多是 limited 的配置或固件生态参考，不能视为完整厂商维修覆盖。

当前 R10 的权威结论是 v4 的 quality_passed_coverage_limited：3 条 supported、47 条 coverage gap，支持场景的直接证据、引用和安全门禁通过，但不完整覆盖。v1–v3 是独立历史快照，不能与 v4 混算。细节见 [R10 v4 覆盖运营](r10-v4-coverage-ops.md) 与 [进度审计](progress-audit.md)。

## 运行时拓扑

~~~mermaid
flowchart LR
    U[用户 / 客服 / 工程师] --> H[Go HTTP API]
    U --> S[只读 SSE]
    H --> A[Application Services]
    W[Go Worker] --> A
    A --> D[Domain Rules]
    A --> P[(PostgreSQL + pgvector)]
    A --> M[(MinIO)]
    W --> Q[River jobs in PostgreSQL]
    A --> PY[Python AI service]
    PY --> AG[PydanticAI Agent]
    AG --> MCP[Read-only Knowledge MCP]
    MCP --> A
    AG --> DS[DeepSeek API]
    W --> PARSE[Docling / Embedding adapter]
    PARSE --> W
~~~

调用方向保持单向：HTTP、SSE、MCP 和 Worker 进入 Application；Application 使用 Domain 规则；适配器实现存储、对象、AI 和协议端口。Python 只能通过受控内部 HTTP/MCP 契约访问 Go，不能连接业务数据库或写入业务事实。

## 进程职责

### Go API

Go API 负责身份与 RBAC、设备和型号解析、诊断会话、工单状态机、审批、协作、幂等、审计、资料来源登记、revision retry/revoke、引用校验、分页与 SSE 补偿。它是资料状态、正式工单和其他业务事实的唯一写入路径。

### Go Worker

Worker 使用 River 消费文档解析与索引任务。它调用 Python 解析/Embedding 服务，并由 Go 在同一业务边界中校验 revision、哈希、维度和适用范围后提交索引。依赖缺失时任务保持可重试，不产生 active 索引事实。

### Python AI 服务

Python 负责 Docling 解析、离线 BGE-M3 Embedding、PydanticAI 运行器、DeepSeek 窄适配与只读 MCP Client。它只返回受契约约束的候选结果，不负责权限、事务、状态迁移、工单写入或审计事实。BGE-M3 从项目内固定缓存离线加载。

### Knowledge MCP

MCP 默认关闭，只提供七个只读知识工具。Go 负责 Bearer 身份绑定、截止时间、结果裁剪、资料过滤、citation 和读取审计；Python 只处理协议与错误边界。不存在 Work Order MCP 或任意 SQL、任意 HTTP、任意文件路径、打印机命令能力。

## 关键时序

### 诊断

~~~mermaid
sequenceDiagram
    participant C as Client
    participant G as Go API
    participant P as Python Agent
    participant K as Knowledge MCP
    participant L as DeepSeek
    participant DB as PostgreSQL

    C->>G: 设备上下文 + 问题
    G->>DB: 鉴权、读取设备与会话
    G->>P: 结构化 Agent 请求
    P->>K: 只读知识查询
    K->>G: 已过滤的工具调用
    G->>DB: tsvector + pgvector 混合检索
    DB-->>G: chunk、版本与 citation 元数据
    G-->>K: 可访问证据
    K-->>P: 裁剪后的工具结果
    P->>L: 仅在受控质量模式发送获准证据
    L-->>P: 结构化候选结果
    P-->>G: 结果、工具摘要与错误摘要
    G->>DB: 再验引用并保存审计
    G-->>C: 结果或人工 handoff
~~~

无直接证据、风险意图、依赖错误、超时或协议错误时，Go 返回安全 handoff，而不是无引用结论。正式工单只能通过单独的 Go 确认接口创建。

### 文档摄取

Go 计算哈希并登记不可变 revision，再将原件写入 MinIO。Worker 通过短时预签名 URL 调用 Python；Python 返回文档中间表示、质量信号、chunk 与 embedding；Go 复核哈希、维度、版本和适用范围后，在业务事务中提交派生索引。原件与来源登记始终保留，索引可重建。

## 模块边界与禁止依赖

- Domain 只表达身份、设备、知识、诊断、工单和审计规则，不依赖 HTTP、MCP、数据库、对象存储、模型供应商或框架。
- Application 编排用例、事务和端口；Adapters 负责 HTTP、MCP、PostgreSQL、MinIO、River、AI 和实时连接。
- Python 不直接连接 PostgreSQL、MinIO 或 Redis，也不能自行写业务事实。
- HTTP handler、Agent 和 MCP 不得绕过 Application/Domain 直接写数据库。
- Redis、Qdrant 和 MySQL 不是当前架构的一部分。

已知实现债务：严格质量 finalizer 的持久化名称为 deepseek_json_finalizer。它没有写能力，也不保存模型正文，但供应商名称进入 Domain 校验和数据库约束，不完全符合供应商中立目标。修正需要兼容迁移，当前仅如实记录，未在本轮修改持久化事实。

## 一致性与降级

正式工单、状态迁移、事件、审批消费和幂等记录必须在同一 PostgreSQL 事务中完成。外部模型、文档解析、Embedding、MinIO 和实时连接都可能失败；服务必须保留普通工单与人工接管路径。引用、权限、版本、资料状态与适用范围由 Go 在返回前再次校验。
