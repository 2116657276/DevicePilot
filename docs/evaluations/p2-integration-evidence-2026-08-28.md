# P2 阶段 3：真实依赖集成交付证据

## 结论

P2 阶段 3 的实现已完成：真实 PostgreSQL/MinIO 附件回归、正向迁移兼容检查、常规 CI 日志归档和手工真实依赖 workflow 已纳入仓库。真实依赖仍是显式、可选门禁，不会让普通单元测试或本机 Fixture 默认写入开发者数据库；CI 只对其临时服务数据库执行集成测试。

## 新增验证入口

| 入口 | 作用 | 默认行为 |
| --- | --- | --- |
| `make integration-attachments` | 运行 `TestRealDiagnosticAttachmentPostgresMinIO` | 未设置 `TEST_REAL_ATTACHMENTS=1` 时跳过 |
| `make migration-compat` | 在指定临时 PostgreSQL 上执行两次正向迁移并校验关键表/扩展 | 未设置 `MIGRATION_CHECK_DATABASE_URL` 时失败，避免误写本机库 |
| `.github/workflows/real-integration.yml` | 创建一次性 PostgreSQL + MinIO 环境，运行上述两类验证并上传日志 | 仅 `workflow_dispatch`，不阻塞普通 push/PR |

真实附件测试覆盖以下业务边界：

- MinIO 原始对象写入、对象哈希/大小校验和 idempotent replay 的临时对象清理；
- PostgreSQL 附件元数据、审计记录、idempotency record 与 River job 在同一事务登记；
- 处理任务读取真实对象并将附件转为 `ready`，随后验证引用、列表和短期预签名下载；
- 其他 actor 读取/列表统一为 `not_found`，不泄露附件存在性；
- 数据库中的附件、任务、审计、幂等行和 MinIO 对象在测试清理时成组移除。

迁移兼容脚本是前向、非破坏性检查：它只在显式 URL 指向 `devicecopilot_migration`/`migration_check` 数据库时运行，或由调用者明确设置 `MIGRATION_CHECK_ALLOW_NONDEDICATED=1`。脚本不会执行 Goose down、删除表或重置数据库；第二次运行必须保持 Goose 版本不变，并验证 `diagnostic_attachments`、`diagnostic_idempotency_claims`、`goose_db_version`、`river_job` 和 `vector` 扩展存在。

## CI 证据

常规 `.github/workflows/check.yml` 现在保存：

- `make migrate`、`make check`、`make release-scan` 的完整日志；
- Go、Node、Python、提交 SHA 和 runner 信息；
- `make web-quality` 日志及原有 Playwright/Lighthouse/视觉工件。

手工 workflow 额外保存迁移兼容、主库迁移和真实附件回归日志，并固定 PostgreSQL `pgvector/pg16` 与 MinIO `RELEASE.2024-06-13T19-44-48Z` 版本。日志只记录工具输出和错误分类，不包含环境密钥、附件正文、用户问题或模型响应。

## 本机状态与解释边界

本次验证分为两层：未设置真实依赖开关时，普通 `go test ./internal/integration` 能安全跳过；随后在本机 PostgreSQL + MinIO 的显式环境中实际执行了真实附件回归。2026-08-28 的结果如下：

- 专用迁移库 `devicecopilot_migration`：`0 → 20 → 20`，双次正向迁移、关键表和 pgvector 扩展均通过；
- 本机业务库：仅应用待执行的 `0020_diagnostic_idempotency_claims.sql`，版本 `19 → 20`；
- `TEST_REAL_ATTACHMENTS=1 make integration-attachments`：通过；测试创建的用户、设备、会话、附件、River job、审计、幂等记录和 MinIO 对象均在清理阶段移除；
- 该回归未启动 Agent、Python AI 或 River Worker，避免把外部模型或异步调度结果混入附件存储契约证据。

上述结果只说明当前提交在该本机隔离依赖上的集成行为，不构成生产 SLA、容量或设备维修准确率。要在新的环境重复验证，可执行：

```bash
MIGRATION_CHECK_DATABASE_URL='postgres://.../devicecopilot_migration?sslmode=disable' make migration-compat
TEST_REAL_ATTACHMENTS=1 \
  TEST_DATABASE_URL='postgres://.../devicecopilot?sslmode=disable' \
  TEST_MINIO_ENDPOINT='127.0.0.1:9000' \
  TEST_MINIO_ACCESS_KEY='...' TEST_MINIO_SECRET_KEY='...' \
  TEST_MINIO_BUCKET='devicecopilot-integration' \
  make integration-attachments
```

上述命令中的密钥只应来自临时 secret store 或本机环境，不得写入文档、CI 输出或 Git。测试结果只说明当前提交在该隔离环境的集成行为，不构成生产 SLA、容量或设备维修准确率。

## 关联约束

- [ADR 0014：受控诊断附件与异步任务运营](../adr/0014-diagnostic-attachments-and-task-operations.md)
- [ADR 0009：本机原生交付与验证](../adr/0009-LOCAL-NATIVE-DELIVERY.md)
- [ADR 0015：公开部署前置条件](../adr/0015-public-deployment-prerequisites.md)
