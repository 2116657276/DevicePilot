# Python AI Data Service

Python 服务只负责 Docling 文档解析、BGE-M3 Embedding 和离线评测数据处理。根据 [ADR 0010](../../docs/adr/0010-pi-agent-runtime.md)，`services/agent-runtime/` 的 TypeScript Pi Runtime 是唯一在线生产 Agent；本服务不再包含在线 Agent Runner、MCP Client 或模型 Provider。

## 稳定职责

- `POST /internal/v1/documents/parse`：读取 Go 授权的短时对象 URL，返回原件哈希、质量信号、chunk、页码、模型版本和 1024 维向量。
- `POST /internal/v1/embeddings`：为不超过 6000 字符的查询生成 BGE-M3 向量。
- Docling/BGE-M3 使用项目内被 Git 忽略的固定模型缓存，不连接业务 PostgreSQL、MinIO 或 Redis。
- 解析或模型依赖不可用时返回受控错误，Go 不会把失败 revision 写成 active。

历史 PydanticAI 结果和迁移报告只作为脱敏对照证据保存在 `docs/evaluations/`，不再由当前 Python 环境重放，也不属于生产回滚路径。需要回滚在线 Agent 时，使用上一版 Pi 发布物或部署镜像；Python 数据服务可独立降级而不改变 Go 业务事实。普通主链路验收使用 Pi Fixture，不调用真实模型。

## 解析版本与运行预算

Go 默认以 `PARSER_VERSION=docling-v2` 调用同一内网路由，消息版本为 `document.parse.v2`。升级时同时替换 Go Worker 与 Python 服务。分页切块最多 1,800 字符。Docling 对合并项只提供多页出处时，记录节名中的页段，单页字段留空。重复文本保留每处切块的独立 ID 和页码，文档内相同内容只编码一次。历史索引继续按原版本读取。重建资料时登记独立修订，在同一发布批次校验切块、向量与能力证据绑定后再启用。

每个 Python 进程的文档解析、单条向量和批量向量共享一个工作槽。下载占用同一工作槽。默认最多四项等待，超过五秒或队满返回 503。客户端断开后取消排队或下载。已经进入线程的工作在安全边界检查取消，原生调用返回后才归还工作槽。

- `AI_MAX_QUEUED_JOBS=4` 设置最大等待数。设为 0 可只接受立即能运行的任务。
- `AI_QUEUE_WAIT_SECONDS=5` 设置等待上限。
- `AI_MODEL_IDLE_SECONDS=0` 使用常驻模式。配置正数可移除已空闲相应秒数的模型实例，下次重新加载。
- 对象最多 64 MiB，文档最多 512 个切块。BGE-M3 逐次编码至多四条文本，使用实际 tokenizer 检查单条和每任务上限。单条上限取模型上限与 8,192 中的较小值，每任务最多 65,536 token。超限返回 422。

## 开发与验证

```bash
uv sync --locked
uv run pytest
uv run ruff check app tests
```

启用 Docling 或 BGE-M3 时使用 `uv sync --locked --extra models`。项目启动脚本会按所选后端加载该依赖组。执行 `scripts/devicepilot.sh prepare-model` 会将固定 BGE-M3 snapshot 准备到 `data/models/bge-m3/`。真实 DeepSeek 不属于普通测试，只能由项目根目录的受保护质量命令显式运行。
