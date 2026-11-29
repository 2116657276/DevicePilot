# 剩余工程发现加固设计

日期：2026-08-12

## 范围

本批次只处理能够在本机完成、不会改变既有业务边界的安全与工程加固：Go API 的默认安全响应头、Knowledge MCP 的身份级并发与累计响应大小约束，以及前端构建产物的稳定分包。每项都通过现有 Go/Vitest/Vite 门禁验证。

多进程/跨实例限流仍保持为明确的 deferred risk：当前实现是本机优先的进程内限制，Redis 需要新增 ADR，不能在本批次隐式引入。本规格形成时客服队列、工单 WebSocket、附件/图片扫描等属于未批准的产品能力扩展；之后经单独授权完成了不引入新基础设施的最小客服队列，仍不包含高并发运营调度、WebSocket 或附件能力。

## 设计

1. HTTP middleware 对 API 和内部 MCP 路由统一设置 `X-Content-Type-Options`、`X-Frame-Options`、`Referrer-Policy`、`Permissions-Policy` 和 API 适用的最小 CSP。不会在本机 HTTP 上伪造 HSTS，也不改变 CORS 或现有响应正文。
2. MCP 在 Bearer 身份解析后按 actor 限制并发请求；合法 JSON-RPC batch 继续最多 8 条并共享 15 秒执行预算。序列化后的累计响应超过固定上限时返回可解释的 HTTP 413，避免批量读取形成输出放大。
3. Vite 使用明确的 React、Ant Design、图标 vendor chunks，保持路由懒加载和源代码依赖不变；构建日志仍保留真实的超大 chunk warning，不通过抬高阈值隐藏问题。

## 验收

- Go 测试验证安全响应头覆盖公共、受保护和错误响应；MCP 测试验证 actor 并发拒绝/释放、响应上限和既有 batch/通知兼容性。
- `make check`、前端 Playwright mock E2E、`make release-scan` 通过；依赖审计若受外部 advisory/ML 解析阻塞，继续如实记录为未完成。
- 不执行 Docker、Docker Compose、OrbStack、容器 build 或容器 run。
