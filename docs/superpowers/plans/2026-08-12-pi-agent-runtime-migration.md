# Pi Agent Runtime Migration Implementation Plan

> 历史实施计划快照（2026-08-12）：本文保留迁移前的任务状态和回滚假设；当前在线 Agent 已统一为 TypeScript Pi Runtime，旧 Python Runner 不属于当前运行路径。当前事实以 [ADR 0010](../../adr/0010-pi-agent-runtime.md)、[系统架构](../../architecture.md) 和 [进度审计](../../progress-audit.md) 为准。

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将在线诊断 Agent从 Python/PydanticAI 等价迁移到隔离的 TypeScript Pi Runtime，并在门禁通过后增加固定角色的自动路由多 Agent。

**Architecture:** Go 保持业务控制面和唯一写入者；Pi 只通过现有 Knowledge MCP 读取证据；Python 保留 Docling/BGE-M3。旧 Runner 在等价与多 Agent 门禁完成前始终可回滚。

**Tech Stack:** Go 1.26、Node.js 24、Pi SDK 0.84.1、MCP TypeScript SDK 1.30.0、TypeScript、Vitest、Python 3.12、PostgreSQL/pgvector。

## Global Constraints

- Pi Runtime 不连接业务数据库、MinIO 或 Redis。
- 禁用全部 Coding Tools、文件、Shell、任意 HTTP、扩展/Skill发现和凭据落盘。
- 模型只返回本轮证据引用索引，Go 保持最终引用和安全门禁。
- 每项行为变更先写失败测试，再实现最小代码。
- 真实 DeepSeek 仅在显式质量命令中执行。

### Task 1: 文档与基线

- [x] 审计忽略规则和敏感文件，初始化仓库并运行 `make check`。
- [x] 新增 ADR 0010，重写架构、Agent、MCP、Python 服务和简历定位文档。

### Task 2: 隔离 Pi Spike

- [ ] 先为 v2 契约、配置、MCP discovery、工具白名单和错误 handoff 编写失败测试。
- [ ] 新增 `services/agent-runtime`，固定依赖版本并实现最小 Runtime。
- [ ] 运行 TypeScript 单测、类型检查、构建和一条显式 DeepSeek smoke。

### Task 3: Go 单 Agent接入

- [ ] 为 runtime 配置、HTTP v2 Adapter、结果映射和安全降级编写失败测试。
- [ ] 增加 `AGENT_RUNTIME=pydantic|pi`，默认保持 pydantic。
- [ ] 扩展 Agent run 观测字段并完成旧/新 Runner 等价评测。

### Task 4: 自动路由多 Agent

- [ ] 为 triage、专家工具面、并行失败和 safety revise/handoff 编写失败测试。
- [ ] 实现固定角色、确定性证据合并和 Go 最终门禁。
- [ ] 前端只展示脱敏阶段，不展示思维链和原始工具正文。

### Task 5: 评测与清理

- [ ] 冻结 40 条单/多 Agent 对照集并实现路由、证据、安全、成本指标。
- [ ] 通过全部门禁并保留一个发布周期后删除旧在线 PydanticAI；未通过则保留并记录原因。
- [ ] 运行 `make check`、依赖审计、敏感信息扫描和公开克隆 smoke。
