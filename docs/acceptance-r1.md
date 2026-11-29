# R1 真实资料摄取验收记录

验收日期：2026-08-02。本文记录 R1 的可复现证据，不作为当前总路线；当前阶段状态见 [`roadmap.md`](roadmap.md) 和 [`progress-audit.md`](progress-audit.md)。

## 结论

R1 已通过真实 smoke。固定的 Creality 官方 Ender-3 V2 Markdown 原件经过 MinIO 上传、PostgreSQL/River 同事务登记、真实 Docling 解析、BGE-M3 embedding 和 Go Worker 提交后进入 `active`，生成 5 个 chunk 和 5 个 1024 维 embedding。测试结束后清理临时数据库记录、River 任务、测试用户和 MinIO 对象。

R1 证明的是一条真实资料摄取闭环，不证明管理员上传 HTTP API、Agent、跨品牌质量或生产能力。持久本机 R2 演示另有 9 个 active revision、43 个 chunk/embedding 和 60 条检索报告（50 条切片内问题、10 条无结果/转人工边界问题）。

## 固定资料

| 字段 | 值 |
| --- | --- |
| manifest | [`data/source-registry/creality-ender3-v2-readme.json`](../data/source-registry/creality-ender3-v2-readme.json) |
| 原件 | `raw-materials/creality/ender-3-v2/commit-88a603b396d09607f4b25bf1bd1c5881092380c/markdown/README.md` |
| source/revision | `creality-ender3-v2-readme` / `commit-88a603b396d09607f4b25bf1bd1c5881092380c` |
| 类型和大小 | `text/markdown` / 3,705 bytes |
| SHA-256 | `e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff` |
| 许可证 | `GPL-3.0-only` |
| 适用范围 | `Creality / Ender-3 V2 / 4.2.7 mainboard` |
| 外发处理 | `allow_external_processing=false` |

本机 manifest 的审核人是格式化占位 UUID，不代表真实个人授权；迁移到其他环境时必须替换为真实管理员账号并重新登记。Prusa YAML/PDF 和 Creality 官方 PDF 均保持独立候选或 `pending`，不是本次 R1 fixture。

## 已验证项目

| 项目 | 结果 |
| --- | --- |
| manifest 严格校验 | 通过：URL、版本、许可证、用途、SHA-256、适用范围、terms URL 和媒体类型 |
| MinIO 原件 | 通过：对象键、文件大小、哈希元数据和预签名 URL |
| PostgreSQL/pgvector | 通过：0001—0004 迁移、1024 维向量和真实适配器测试 |
| River | 通过：来源登记与任务同事务、唯一投递、重试和清理 |
| Python | 通过：Python 3.12.13、Docling、BGE-M3 本地模型 |
| 质量门禁 | 通过：非分页 Markdown 以 section/chunk hash 验证；PDF 缺页码仍会进入 `needs_review` |
| 幂等/审计 | 通过：重复登记不产生第二个任务或重复登记审计 |
| 普通门禁 | 通过：`make check`、Go race、Python 36 项测试和 Ruff |

## 复现入口

完整环境、模型缓存、共享密钥和清理方式见 [`r1-real-ingestion.md`](r1-real-ingestion.md)。首轮真实 smoke 使用：

```text
TEST_REAL_KNOWLEDGE=1 make integration-knowledge
```

必须显式提供专用 `TEST_DATABASE_URL`、MinIO bucket、Python 地址、共享密钥、manifest 绝对路径和匹配原件路径；普通 `make check` 不会下载模型或访问真实资料。

## 证据边界

当前真实 smoke 不代表：

- 管理员知识库 HTTP 上传、重试和撤销接口已经启用；这些接口当前仍返回 `501 knowledge_not_ready`；
- R4 的 PydanticAI/DeepSeek Agent 不属于本次 R1 验收范围；当前代码门禁和 BGE-M3 项目缓存预检已完成，真实 DeepSeek 跨进程 smoke 仍需另行验收；
- Prusa 资料不作为 Creality 诊断证据；
- 真实设备维修准确率、生产 SLA 或串口/G-code 控制能力。
