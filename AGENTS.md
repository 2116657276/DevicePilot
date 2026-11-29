# AGENTS.md

- 开始修改前先阅读 `docs/architecture.md` 与相关 ADR（大小写展示差异由质量门禁兼容）。
- Go 负责业务规则、鉴权、事务、审计和数据库写入。
- 业务代码遵循 KISS（Keep It Simple, Stupid）原则：优先采用最小可行的模块、接口和依赖，避免为尚未验证的需求提前抽象、过度分层或引入新框架；新增复杂度必须由明确需求、架构约束和自动化测试证明必要。
- TypeScript Pi Runtime 是唯一在线生产 Agent；Python 只负责解析、Embedding、离线评测，以及门禁完成前的旧基线对照代码。两者都不得直接连接业务数据库。
- Pi Runtime 必须禁用 `read`、`bash`、`edit`、`write`、`grep`、`find`、`ls` 等内置 Coding Tools，不得发现用户目录或项目目录中的扩展、Skills、Prompt、凭据和文件会话。
- Pi Runtime 只允许通过登记的 `knowledge.read.v1` MCP 工具读取证据，不得访问任意 URL、Shell、文件系统、SQL、MinIO、Redis 或业务写接口。
- Agent 只能调用已登记的只读知识工具，不得提交正式工单。
- API 变更先更新 OpenAPI，再实现代码和测试。
- 所有资料必须记录来源、版本、许可证、哈希和适用范围。
- 不记录模型思维过程，只保存工具摘要、结果摘要、引用和错误。
- 不引入 MySQL、Qdrant；Redis 只有在 ADR 批准后才能使用。
- 领域层不得依赖 HTTP、MCP、模型供应商或基础设施实现。
- 状态流转、权限、幂等、审批重放和安全升级必须有自动化测试。
- 完成前运行 `make check`；发现约束冲突时停止并报告。
- Pi SDK、MCP TypeScript SDK 和其他 Agent Runtime 依赖必须固定精确版本并提交 lockfile；升级必须通过契约与安全回归。

本仓库按 `docs/roadmap.md` 的阶段门禁推进。没有明确 ADR 和测试之前，不得把 Agent 输出当作业务事实，也不得增加真实打印机控制、G-code 执行或自动维修动作。新增原始资料默认保存在 `data/raw/`；当前下载的工作副本位于被 Git 忽略的 `raw-materials/`。来源、版本、许可证、哈希和外发权限必须登记。

模型权重是独立的本机缓存，不属于原始资料或业务数据。固定的 BGE-M3 snapshot 使用 `scripts/devicecopilot.sh prepare-model` 下载到被 Git 忽略的 `data/models/bge-m3/`，运行时从本地目录离线加载；不得提交 Git、上传 MinIO 或复制到公开报告。完成清理时可删除 Python `__pycache__`、`.pytest_cache`、`.ruff_cache` 和非空源码目录中的冗余 `.gitkeep`，但不得删除历史验收文档、迁移、来源 manifest、当前评测报告或未审核原始资料。
