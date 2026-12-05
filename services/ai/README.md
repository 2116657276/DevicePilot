# Python AI Data Service

Python 服务只负责 Docling 文档解析、BGE-M3 Embedding 和离线评测数据处理。根据 [ADR 0010](../../docs/adr/0010-pi-agent-runtime.md)，`services/agent-runtime/` 的 TypeScript Pi Runtime 是唯一在线生产 Agent；本服务不再包含在线 Agent Runner、MCP Client 或模型 Provider。

## 稳定职责

- `POST /internal/v1/documents/parse`：读取 Go 授权的短时对象 URL，返回原件哈希、质量信号、chunk、页码、模型版本和 1024 维向量。
- `POST /internal/v1/embeddings`：为不超过 6000 字符的查询生成 BGE-M3 向量。
- Docling/BGE-M3 使用项目内被 Git 忽略的固定模型缓存，不连接业务 PostgreSQL、MinIO 或 Redis。
- 解析或模型依赖不可用时返回受控错误，Go 不会把失败 revision 写成 active。

历史 PydanticAI 结果和迁移报告只作为脱敏对照证据保存在 `docs/evaluations/`，不再由当前 Python 环境重放，也不属于生产回滚路径。需要回滚在线 Agent 时，使用上一版 Pi 发布物或部署镜像；Python 数据服务可独立降级而不改变 Go 业务事实。普通主链路验收使用 Pi Fixture，不调用真实模型。

## 开发与验证

```bash
uv sync --locked
uv run pytest
uv run ruff check app tests
```

启用 Docling 或 BGE-M3 时使用 `uv sync --locked --extra models`。项目启动脚本会按所选后端加载该依赖组。执行 `scripts/devicepilot.sh prepare-model` 会将固定 BGE-M3 snapshot 准备到 `data/models/bge-m3/`。真实 DeepSeek 不属于普通测试，只能由项目根目录的受保护质量命令显式运行。
