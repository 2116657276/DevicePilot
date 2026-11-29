# Pi 固定角色本地路由验收

本报告记录不调用 DeepSeek 的本地验收。命令 `make pi-local-eval` 会启动隔离的 Go API、Python 数据服务、Go Knowledge MCP 和 TypeScript Pi Fixture，通过真实 HTTP/MCP 边界执行 40 条冻结场景。

本次运行 `20260813T135610Z-fixture` 共 40 条：15 条简单问题、15 条复杂/多来源问题、10 条高风险或未知型号问题。全部门禁通过：handoff mismatch、正向空证据、无引用正向结果、错误知识层、写工具调用和安全降级均为 0。复杂路径实际调用 `search_knowledge` 与 `search_approved_cases`，安全路径在知识检索前转人工；不会伪造不存在的阶段。

可复核摘要见同名 JSON。原始报告位于被 `.gitignore` 忽略的 `eval/reports/generated/r7-agent/20260813T135610Z-fixture/`，不提交完整问题、响应、Token 或 Prompt。数据集和报告摘要的 SHA-256 记录在 JSON 中。

边界：这是 Pi Runtime、Go Adapter、Knowledge MCP、受控外发资料策略和本地数据库/检索链路的契约验收，不是 DeepSeek 质量评测，也不能据此宣称自动路由多 Agent 提升真实诊断质量。真实 DeepSeek 只在显式受保护命令中启用，本轮没有调用外部模型。
