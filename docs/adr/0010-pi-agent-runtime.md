# ADR 0010：以 Pi 作为在线 Agent Runtime

- 状态：已接受；Pi 已成为唯一在线生产入口，旧 Python 在线链路已清理；内部 Agent 协议的 v2 表述已由 ADR 0012 更新
- 日期：2026-08-12
- 部分取代：ADR 0003 中“Python 负责在线 Agent”的决定

## 背景

DevicePilot 已有 Go 业务控制面、Python 文档与 Embedding 服务、七个只读 Knowledge MCP 工具、Pi 单 Agent、引用复核、人工接管和工单确认。下一阶段需要验证自动复杂度路由和受限专家协作，但不应自行重写通用 Agent loop、Provider 适配、会话事件和工具调用协议。

## 决策

新增一个薄 TypeScript 服务，使用固定版本的 Pi SDK 承担在线 Agent loop、Provider、内存会话、模型事件和受限多 Agent 编排。Go 继续作为唯一业务控制面和业务写入者；Python 回归 Docling、BGE-M3、解析、Embedding 与离线评测。普通开发验收使用确定性 Fixture，受保护质量命令才显式启用 DeepSeek。

Pi Runtime 通过官方 MCP TypeScript Client 调用现有 `knowledge.read.v1` Go MCP Server。主迁移期不替换现有 Go MCP 实现，避免同时改变 Agent 行为和协议安全边界。官方 Go MCP SDK 只有在独立黑盒兼容测试全部通过后才可替换协议适配层。

ADR 0012 已更新本段的内部协议决定：生产 Go 入口现在直接使用 `agent.request.v3` / `agent.result.v3` 与 `/internal/v3/agent/run`，仍不保留进程内运行时选择分支。Pi Runtime 暂存的 v2 兼容路由只服务于旧契约回归，不是当前 Go 路径或新增功能的目标；在完成调用方盘点、迁移窗口和 v3 回归前，不得无证据地删除它。当前运行时只有有界的单 Pi Agent；旧的固定专家角色描述是历史探索方向，不属于当前可用拓扑，若要恢复必须经独立 ADR、收益对照和安全门禁。

Pi 单 Agent 的历史对照以已提交、脱敏的 PydanticAI 报告为准；当前仓库不再包含可运行的 PydanticAI endpoint、Runner、MCP Client 或专用依赖。普通验收通过本地 Fixture 完成，不以新的真实 DeepSeek 调用作为本轮前置条件。

## 安全边界

- Pi 使用内存会话，不以 Pi 文件会话保存业务状态。
- 禁用全部内置 Coding Tools、Shell、文件读写、任意 HTTP、项目/用户扩展、Skills 和凭据落盘。
- Runtime 不连接 PostgreSQL、MinIO、Redis，不创建或更新工单。
- Agent 只能返回本次 MCP 证据的引用索引；完整引用由本地证据包重建并由 Go 再次校验。
- Go 对权限、引用、危险步骤、资料适用范围、人工接管和正式工单拥有最终决定权。
- 不保存思维链、完整 Prompt、完整工具正文或 Provider 密钥。

## 备选方案

- 不采用 Claude Agent SDK：它更适合带文件系统和 Shell 的编码自动化，并增加 Claude Runtime、沙箱和供应商绑定；本项目使用 DeepSeek 和纯只读领域工具。
- 不采用 LangGraph：ShareO 已用 LangGraph 展示显式状态图；DevicePilot 使用 Pi 可以验证对成熟通用 Agent harness 的领域化改造，并避免两个项目同质化。
- 不采用 AutoGen/CrewAI：当前只有固定角色和确定性安全控制流，不需要自由会话式群组编排。
- 不迁移 Go 后端：身份、事务、审计、知识治理和工单状态机已经经过测试，迁移不能增加 Agent 价值。

## 回滚与退出条件

生产环境不提供 `AGENT_RUNTIME` 双切换。若发布后需要回滚，整体使用上一版 Git 发布物或部署镜像，避免一个进程内存在两套在线协议与安全语义。Python 在线 Agent endpoint、PydanticAI Runner、Python MCP Client 和专用依赖已删除，Python 解析与 Embedding 服务继续保留。自动路由专家仍须通过独立对照评测，未达到质量提升门禁时只描述为受控工作流，不宣称多 Agent 提升质量。
