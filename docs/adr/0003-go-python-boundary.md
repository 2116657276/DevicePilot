# ADR 0003：Go 业务控制面与 Python AI 边车分工

- 状态：已被 ADR 0010 部分取代
- 日期：2026-08-02

## 背景

Go 适合稳定的企业业务、事务和并发，Python 生态更适合 Docling、Embedding、OCR 和 Agent。若让 Python 直接访问业务数据库或让 Go 承担所有模型细节，边界、测试和替换成本都会变差。

## 决策

Go 负责身份、授权、领域规则、事务、数据库写入、MinIO 权限、MCP 只读适配、实时通道和审计。本 ADR 原定由 Python 同时负责在线 Agent 与 AI 数据处理；自 2026-08-12 起，在线 Agent 与 DeepSeek 编排职责迁移到 ADR 0010 定义的 TypeScript Pi Runtime，Python 保留解析、OCR 适配、Embedding 和离线评测。TypeScript 和 Python 都不持有业务数据库连接，也不能创建正式工单。

## 后果

模型运行时和解析器可以独立迭代，Go 能在边界重新验证结果；目标形态需要维护 Go、TypeScript、Python 三个职责单一的进程和版本化内部契约，必须加入超时、鉴权、契约测试和跨进程可观测性。

## 拒绝的方案

不使用 Python 直接 ORM 写业务表，不在 Go 内嵌多个 Agent 框架，也不把所有文档处理逻辑复制到 Go。简单的文本清洗若不需要 Python 依赖，可在 Worker 内完成，但仍需遵守同一中间表示契约。
