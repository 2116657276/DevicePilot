# ADR 0003：Go 业务控制面与 Python AI 边车分工

- 状态：已接受
- 日期：2026-08-02

## 背景

Go 适合稳定的企业业务、事务和并发，Python 生态更适合 Docling、Embedding、OCR 和 Agent。若让 Python 直接访问业务数据库或让 Go 承担所有模型细节，边界、测试和替换成本都会变差。

## 决策

Go 负责身份、授权、领域规则、事务、数据库写入、MinIO 权限、MCP 只读适配、实时通道和审计。Python 只负责 PydanticAI、DeepSeek、解析、OCR 适配、Embedding 和离线评测，通过内部 HTTP/MCP 契约与 Go 通信。Python 不持有业务数据库连接，不创建正式工单。

## 后果

模型和解析器可以独立迭代，Go 能在边界重新验证结果；需要维护两个进程和版本化内部契约，必须加入超时、鉴权、契约测试和可观测性。

## 拒绝的方案

不使用 Python 直接 ORM 写业务表，不在 Go 内嵌多个 Agent 框架，也不把所有文档处理逻辑复制到 Go。简单的文本清洗若不需要 Python 依赖，可在 Worker 内完成，但仍需遵守同一中间表示契约。
