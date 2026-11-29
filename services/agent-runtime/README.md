# DevicePilot Pi Agent Runtime

本目录是隔离的 TypeScript 在线 Agent Runtime。它使用锁定版本的 Pi SDK 与官方 MCP TypeScript Client，只调用 Go 控制面提供的七个 `knowledge.read.v1` 只读工具；不连接 PostgreSQL、MinIO 或 Redis，不执行 Shell，不读写项目文件，不持久化会话或凭据，也不提供任意 URL 工具。

## 安全边界

- 每次 Agent 执行都创建 `SessionManager.inMemory()`，并使用内存 Settings 与 Credential Store。
- `noTools: "all"` 后只注入七个 MCP 工具；实际活动工具集合不完全一致时立即失败。
- ResourceLoader 关闭 Extension、Skill、Prompt Template、Theme 与项目上下文发现。
- DeepSeek Key 只从环境变量进入内存 Credential Store，运行结束后删除；日志和结果都不回显 Key、session token、Prompt、思维链或完整工具正文。
- 模型只返回 `citationIndexes`；URL、revision、excerpt 等完整引用字段由 Runtime 从本轮 MCP 证据重建，之后仍由 Go 复核。
- 单 Agent 总预算 30 秒、最多 8 次工具调用、累计 12,000 字符观察结果；Provider 或 MCP 失败转为受控 handoff。

## 接口

- `GET /healthz`：只表示进程存活。
- `GET /readyz`：受内部密钥保护；生产依赖还需由 Go 传入 `X-Agent-Session-Token`、`X-Agent-Actor-ID` 与 `X-Agent-Deadline`，以实际校验 Pi 模型目录、MCP 协议和七工具清单。
- `POST /internal/v2/agent/run`：暂存的旧 `agent.request.v2` 兼容入口，只用于旧契约回归；当前 Go 路径和新增调用方不得使用，退役前须完成调用方盘点与 v3 迁移。
- `POST /internal/v3/agent/run`：当前 Go 生产路径，接收带有界会话状态和 `evidencePolicy` 的 `agent.request.v3`，返回 `agent.result.v3`；v3 不改变公开 `/v1` API。

## 本地验证

```bash
npm ci
npm run typecheck
npm test
npm run build
npm audit --audit-level=high
```

普通测试只使用确定性 Provider 与本机 MCP fixture，不调用 DeepSeek。真实模型 smoke 必须由受保护质量命令显式执行。
