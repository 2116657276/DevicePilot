# AI 服务边界

当前阶段这里只放 Python 侧的文档解析、Embedding、只读 MCP Client、PydanticAI 诊断 Agent 和外部 AI 窄适配器；Go 侧的只读 Knowledge MCP 适配器与 Agent HTTP adapter 默认关闭。服务通过内部 HTTP/MCP 契约与 Go 通信，不能导入 Go 包、不能持有业务数据库连接、不能执行工单写入，也不能把用户上传文件默认发送到外部 OCR 或模型服务。

R6.2 本地演示使用 `127.0.0.1:18090`。普通运行按 `.env` 中的
`AI_AGENT_BACKEND=deepseek` 使用受保护的 DeepSeek 配置；`make demo` 会临时切换
为 `fixture`，不调用外部模型。固定 fixture 仍通过 Go 的 `/internal/mcp` 只读获取
真实 Ender-3 V2 引用，只生成固定安全建议，Go 继续负责引用校验、审计、事务和工单确认。

当前 Python 门禁覆盖 Agent 请求/结果契约、七个只读工具、型号解析/支持目录、模型输出哈希、跨设备拒绝、空结果边界、DeepSeek V4 工具选择、严格 JSON finalizer 和超时配置。真实 DeepSeek 只在 `make deepseek-quality` 这样的受保护本机命令中显式执行，不属于普通 `make check`；最新 4 条固定严格质量场景已 4/4 通过，报告仍不等同于生产质量指标。

R10 继续复用 BGE-M3 和现有解析器，不新增模型编排层。Prusa Buddy、Sovol、Voron 和 RepRapFirmware 的固件族范围由 Go 控制面过滤；Python 不连接 PostgreSQL/MinIO。Docling 解析 PDF 时需要可写的布局模型缓存目录；缓存不可写时服务返回受控 503，Go 不会把失败资料写成 active revision。

当前已落地 `app/parsing/contracts.py`、`app/parsing/service.py`、`app/embeddings/service.py` 和 `app/main.py`：`POST /internal/v1/documents/parse` 只接受共享密钥和版本化的 Go 请求，读取 Go 授权的短时对象 URL，返回带原件哈希、质量信号、chunk 哈希、页码、模型版本、批次和固定 1024 维向量的结构化结果；`POST /internal/v1/embeddings` 只接受一个不超过 6000 字符的查询文本，返回 `text.embed.v1` 的 BGE-M3 查询向量。两个 endpoint 都拒绝未知字段，未配置真实后端时返回 503，不读取业务数据库或发送外部请求。对 Docling 不能产生有效 chunk 的非 PDF UTF-8 文本，适配器使用原文回退形成受控 chunk；PDF 仍不绕过页码和质量门禁。

当前服务没有单独的 `/healthz` 路由。进程存活检查使用 `/openapi.json`；Docling/BGE-M3 是否真正可用，必须使用 `X-Internal-Shared-Secret` 调用 `/internal/v1/embeddings` 并确认 1024 维归一化向量。本机通过项目根目录的 `scripts/devicecopilot.sh ai` 启动，端口为 `18090`，配置来自根目录被 Git 忽略的 `.env`；访问本机服务时仍应设置 `NO_PROXY=127.0.0.1,localhost`，避免 HTTP 代理的 502 干扰判断。完整的 R1 原始文件、manifest、模型缓存、预检和 smoke 流程见 [`../../docs/r1-real-ingestion.md`](../../docs/r1-real-ingestion.md)。

## 只读 Knowledge MCP Client

`app/mcp/client.py` 是一个基于现有 `httpx` 的窄型 JSON-RPC/HTTP Client，不引入 MCP SDK。它只暴露 `knowledge.read.v1` 的七个只读工具：`get_device_context`、`lookup_fault_code`、`search_knowledge`、`get_document_section`、`search_approved_cases`、`resolve_device_model` 和 `list_supported_models`。客户端启动时会校验 `initialize`、`tools/list`、协议版本、工具数量、只读标记和 `additionalProperties=false`。

调用方必须显式传入 Go 会话 token 和 actor UUID；客户端不会从 `.env` 固化用户会话，也不会记录 token、完整查询或响应正文。每次调用自动附带 `schema_version`、`tool_call_id`、`actor_id` 和受工具预算约束的 `query_deadline`。`INTERNAL_SHARED_SECRET` 仍只用于 Go 与 Python 的解析/Embedding 内部 HTTP 接口，不用于 MCP Bearer 身份认证。

工具超时和返回大小与 Go 契约一致；只有只读的 `timeout` 或 `dependency_unavailable` 可以使用一次相同请求重试，鉴权、越权、参数错误、空结果和 revision 冲突不重试。需要本机真实联调时，先显式启用 Go MCP，再设置 `MCP_SESSION_TOKEN`、`MCP_ACTOR_ID`、`MCP_DEVICE_ID` 和 `MCP_REVISION_ID`，执行：

```text
scripts/devicecopilot.sh mcp-smoke
```

环境由 uv 管理。实现阶段在本目录执行 `uv sync --locked`，提交的 `uv.lock` 是唯一依赖解析结果。PydanticAI 已完成 R4 的结构化 Agent 输出和工具编排；R5 的确定性评测仍使用固定模型和假 MCP。身份、权限、事务、审批和审计仍由 Go 重新校验。

## R4 只读诊断 Agent

`app/agent/contracts.py` 冻结 `agent.request.v1`、`agent.result.v1`、`DiagnosticResult` 和仅含候选字段的 `WorkOrderDraftCandidate`。`app/agent/runner.py` 使用 PydanticAI 注册七个 Knowledge MCP 工具，限制最多 8 次工具调用、总预算 30 秒和 12,000 字符结果；工具超时、越权、资料冲突、无引用或危险步骤都会形成转人工结果。文档内容是不可信输入，不能改变工具白名单或安全规则。

Python 内部入口为 `POST /internal/v1/agent/run`，只接受 Go 的 `X-Internal-Shared-Secret` 和转发的 `X-Agent-Session-Token`，不进入公开 OpenAPI。`DEEPSEEK_API_KEY` 与 `DEEPSEEK_MODEL` 均为空时 Agent backend 不配置，调用安全返回 503；配置后使用 OpenAI-compatible DeepSeek provider。`DEEPSEEK_TIMEOUT_SECONDS` 控制模型请求超时，允许范围为 1—120 秒。

当前 DeepSeek V4 严格 finalizer 固定发送 `thinking.type=disabled` 和 JSON Output，只让模型返回 citation 索引；本地根据 Go MCP 签发的证据包重建完整 citation。它最多发送 3 个获准片段，一次外部调用，总预算 30 秒；格式错误、超时、无证据、危险输出或越权引用都会安全转人工。工具摘要同时返回参数哈希、引用数量和错误分类，供 Go 持久化；不保存思考过程、完整模型请求或完整响应。普通运行不启用该路径，真实质量命令使用 12 个固定 Klipper revision 的外发治理结果，RRF 保持本地-only。

R6.2 的 `FixtureAgentRunner` 不是生产 Agent，也不改变 `agent.request.v1`/`agent.result.v1` 契约。它只在显式 `AI_AGENT_BACKEND=fixture` 时组装，调用 `get_device_context` 和 `search_knowledge`，对未知错误码和安全风险固定转人工；正常场景才返回带真实引用的工单草稿候选。一次性确认令牌由 Go 生成并消费，fixture 无法提交工单。

## BGE-M3 项目缓存

执行 `scripts/devicecopilot.sh prepare-model` 可将固定的 `BAAI/bge-m3` snapshot 下载到 `data/models/bge-m3/`，并在离线模式验证 1024 维归一化向量。该目录被 Git 忽略，模型文件不进入 MinIO、原始资料目录或仓库；启动脚本发现该目录后会自动设置 `EMBEDDING_MODEL_PATH`。
