# ADR 0009：本机原生交付与验证

- 状态：已接受
- 日期：2026-08-06

## 背景

项目当前主要用于本机开发、演示和简历证据收集。Docker Compose 会额外引入镜像构建、模型挂载、网络和下载变量，但不能提高现有 Go 控制面、PostgreSQL/pgvector、MinIO、Python AI 和前端业务验证的可信度。本阶段已有本机 PostgreSQL、MinIO、BGE-M3 模型缓存和项目 `.env`，应优先保持 KISS 和可追溯性。

## 决策

R9 采用本机原生交付，不创建 Dockerfile、Compose 文件或镜像下载链路。统一使用 `scripts/devicepilot-local.sh` 管理本机 MinIO、Python AI、Go API、Go Worker 和前端的启动、停止、状态检查与验证；Go API、Python AI、前端、PostgreSQL 和 MinIO 继续使用固定本机端口。

本机验证必须显式记录：

- 数据库迁移版本、active revision/chunk/embedding、active 型号和审核来源数量；
- BGE-M3 模型名、版本和 snapshot；
- 健康检查、就绪检查和只读 HTTP 基准的请求数、并发数、P50/P95、最大延迟和吞吐；
- R7 检索质量/安全门禁和 R8.2 事件补偿报告的固定路径与摘要；
- `make check`、Go race、PostgreSQL 集成测试和发布扫描的状态与耗时。

报告只保存计数、指标、固定 ID/报告路径和错误分类，不保存 `.env`、密钥、会话令牌、原始问题、模型响应或资料正文。性能数字仅表示本机单实例验证，不宣称生产 SLA、并发容量或真实维修准确率。

## 后果

开发者无需先下载镜像即可启动和验证业务；本机 MinIO 使用被 Git 忽略的 `data/local/minio/`，模型继续从本机缓存加载。环境依赖缺失时报告会明确标记 `blocked` 或 `safe_degraded`，不会用 Docker 或 fixture 伪造真实 PostgreSQL/模型指标。

未来若确有部署环境或团队协作需求，再单独增加部署 ADR 和容器化方案；容器化不属于 R9 完成条件。后续的本机 OrbStack Fixture 独立记录在 [ADR 0016](0016-local-orbstack-fixture.md)。
