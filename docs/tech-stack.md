# 技术栈与选型原则

## 核心技术

| 层 | 选择 | 原因和边界 |
| --- | --- | --- |
| 业务后端 | Go 1.26.x，以 `go.mod` 为准 | 并发、类型安全、部署简单；使用标准库优先 |
| HTTP | `net/http` + chi | chi 只补充路由和中间件，避免引入重量级 Web 框架 |
| JSON/日志/测试 | `encoding/json`、`log/slog`、`testing` | 使用标准库，日志结构化且可脱敏 |
| PostgreSQL | pgx + sqlc + goose | 驱动、类型安全 SQL 和可审计迁移 |
| 向量检索 | pgvector + PostgreSQL `tsvector` | 单一数据平面，支持混合检索和事务 |
| 对象存储 | MinIO | 本机已有，当前保存知识原件；附件能力预留，不保存业务事实 |
| 异步任务 | River v0.42.0 | PostgreSQL-backed，默认不引入 Redis |
| API 契约 | OpenAPI 3 + oapi-codegen | 先契约、再生成类型和接口 |
| 实时通道（目标） | SSE + `coder/websocket` | 当前实现诊断 SSE、历史读取和断线恢复；工单 WebSocket 属于 R8，`coder/websocket` 尚未加入 `go.mod` |
| 指标 | Prometheus Go client | 单一成熟客户端，固定名称和低基数标签；指标不可用不影响业务事务；R5.4 已接入 HTTP 与登录指标 |
| Agent | PydanticAI | 结构化输出、工具 Schema、延迟审批能力；Go 仍是授权边界 |
| 模型 | DeepSeek API | 通过 OpenAI-compatible 接口适配，模型名仅由环境变量决定 |
| 文档解析 | Docling | 本地优先保留层级、表格和页码 |
| OCR | Unlimited-OCR 适配器 | 只处理管理员允许外发的公开扫描资料，默认关闭 |
| Embedding | 本地 BGE-M3 | 多语言、中文问题与英文资料可对齐，原文不发送给 DeepSeek |
| 模型缓存 | Hugging Face Hub | 只用于一次性下载固定 BGE-M3 snapshot 到被忽略的 `data/models/`；运行时从本地目录离线加载 |
| Python 环境 | uv + Python 3.12 | lockfile 可复现；未来 GPU 自托管才评估 Conda |
| 前端 | React + Vite + Ant Design + TanStack Query + React Router | 成熟组件、路由守卫与数据请求缓存；提供本机诊断工作台和管理员质量/资料控制台 |

前端当前已完成最小角色协作闭环：诊断工作台和管理员控制台按路由懒加载，TanStack Query 管理服务端状态，表单/弹窗只保留局部交互状态；受保护请求的 401 会清理内存会话，查询错误提供可操作重试。该实现仍以本机演示为边界，不等同于生产级多实例权限运营。

## 依赖控制

Go 运行时依赖保持最小。当前边界依赖是 chi、pgx、goose、oapi-codegen 运行时、River、MinIO SDK 和 Prometheus client；`coder/websocket` 只是 R8 的候选依赖，尚未加入 `go.mod`。Prometheus 只负责低基数指标导出，不进入业务事务。任何新增依赖都必须说明为何不能用标准库或现有组件，并更新 `THIRD_PARTY_NOTICES.md`。代码生成工具只在开发或 CI 使用，不把生成器嵌入运行时。

当前 Go 运行时已落地 chi、pgx、goose、oapi-codegen 运行时、pgvector-go、uuid、bcrypt、MinIO SDK 和 River v0.42.0（版本以 `go.mod` 为准）；River Worker 已有独立组装入口。`coder/websocket` 目前不在 `go.mod`，真正实时通道仍未实现；只有 R8 通过契约评审后才能加入。MinIO 与 Python 解析器只在 Worker 配置完整时启用，不能把 SDK 或内部契约存在等同于生产服务已配置。

Python 只使用一个 Agent 编排框架 PydanticAI，不同时引入 LangChain、LlamaIndex 或其他工作流框架。Docling、BGE-M3 和 OCR 通过窄适配器接入，便于替换和离线测试；Hugging Face Hub 仅用于显式准备固定模型缓存，不参与业务数据库或业务请求。`services/ai/uv.lock` 必须提交，依赖升级使用 `uv lock` 并在评测报告中记录。

## 版本策略

实现阶段在 `go.mod`、`pyproject.toml`、`uv.lock` 和前端 lockfile 中固定可复现版本。模型名称、API 地址、Embedding 设备和 OCR 能力全部由环境变量配置；换模型不得改变领域接口或引用格式。数据库扩展和迁移版本必须通过启动检查明确报告，不能静默创建生产数据。

## 明确不选

不使用 MySQL、Qdrant、默认 Redis、多个 Agent 框架、任意 SQL 工具、复杂微服务编排或真实打印机控制库。Redis 如果未来用于跨进程广播或短期缓存，必须先用 ADR 证明 PostgreSQL/River 不能满足需求，并定义故障降级和数据一致性策略。
