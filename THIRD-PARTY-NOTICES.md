# 第三方组件与资料说明

本文件记录当前已使用、已锁定或明确计划使用的第三方组件、外部资料和许可证边界。是否已进入运行时以 `go.mod`/`pyproject.toml` 及代码为准；发布前必须重新核验许可证、版权声明和服务条款。

## 运行时和开发组件

| 组件 | 用途 | 许可证/来源 | 使用边界 |
| --- | --- | --- | --- |
| Go 标准库 | HTTP、JSON、上下文、日志、测试 | Go License | 业务控制面优先使用 |
| chi | Go 路由和中间件 | MIT；<https://github.com/go-chi/chi> | 只负责 HTTP 适配，不进入领域层 |
| pgx | PostgreSQL 驱动与连接池 | MIT；<https://github.com/jackc/pgx> | 只在 PostgreSQL 适配器使用 |
| pgvector-go | pgvector 1024 维类型映射 | MIT；<https://github.com/pgvector/pgvector-go> | 只在生成的 PostgreSQL 类型中使用，不替代 PostgreSQL |
| sqlc | 从 SQL 生成类型安全访问代码 | MIT；<https://github.com/sqlc-dev/sqlc> | 生成物不能替代领域规则 |
| goose | 数据库迁移 | MIT；<https://github.com/pressly/goose> | 迁移只能追加，不覆盖历史 |
| oapi-codegen | 从 OpenAPI 生成 Go 类型和接口 | BSD-3-Clause；<https://github.com/oapi-codegen/oapi-codegen> | 先改契约再生成 |
| coder/websocket | WebSocket 连接适配 | BSD-2-Clause；<https://github.com/coder/websocket> | R8 计划依赖；当前尚未加入 `go.mod` |
| River v0.42.0（含 riverpgxv5 驱动） | PostgreSQL 上的 Go 任务队列 | MIT；<https://github.com/riverqueue/river> | 默认异步方案，不依赖 Redis；任务参数不承载业务事实 |
| MinIO SDK v7.0.97 | 对象存储和预签名 URL | Apache-2.0；<https://github.com/minio/minio-go> | 当前保存知识原件；附件对象能力预留，不存业务事实；版本以 `go.mod`/`go.sum` 为准 |
| Prometheus Go client v1.22.0 | HTTP 请求、延迟和登录结果指标 | Apache-2.0；<https://github.com/prometheus/client_golang> | 只导出固定低基数标签；不记录用户、设备、查询或 token |
| Pi SDK / `@earendil-works/pi-coding-agent` | TypeScript 在线 Agent loop、结构化输出和受限工具编排 | MIT；以 `services/agent-runtime/package-lock.json` 锁定版本 | 唯一在线 Agent Runtime；禁用 Coding Tools、文件会话和任意外部工具 |
| PydanticAI（历史） | 迁移前 Python Agent 对照实现 | MIT；<https://github.com/pydantic/pydantic-ai> | 不再是运行时依赖；仅在已提交脱敏评测报告中作为历史实现标签出现 |
| Docling | PDF/DOCX 等文档解析和结构化分块 | MIT；<https://github.com/docling-project/docling> | 本地优先，解析结果需质量门禁 |
| Hugging Face Hub | 下载固定模型 snapshot 到本机缓存 | Apache-2.0；<https://github.com/huggingface/huggingface_hub> | 仅用于 `prepare-model`，运行时从本地目录离线加载 |
| BGE-M3 | 本地多语言 Embedding | MIT；<https://huggingface.co/BAAI/bge-m3> | 固定 snapshot 下载到被 Git 忽略的 `data/models/bge-m3/`；向量生成不把原文发送给模型服务 |
| Unlimited-OCR | 复杂或扫描资料 OCR 适配器 | MIT；<https://github.com/baidu/Unlimited-OCR> | 默认关闭云端外发，需管理员允许 |

## 资料来源

| 资料 | 用途 | 许可证/条款 | 首版策略 |
| --- | --- | --- | --- |
| Marlin 文档与配置 | 固件概念、故障排查和参考配置 | 以固定仓库 revision 的声明为准；<https://marlinfw.org/> | 当前以 Creality Ender-3 V2 语境导入，不作为硬件品牌 |
| Marlin Configurations | Ender-3 V2、Ender-3 S1、Elegoo Neptune 参考配置 | GPL-3.0；<https://github.com/MarlinFirmware/Configurations> | 已按型号独立登记 active revision；配置只作可追溯参考，不把它当作完整设备事实 |
| Klipper 配置与文档 | CR-10、Ender-3 S1、Ender-3 V2、Elegoo Neptune 配置及固件生态参考 | GPL-3.0；固定 revision `9c1ae230eaebd5ec4df76d5a87537e2f35defab0`；<https://github.com/Klipper3d/klipper> | 2026-08-05 已审核并摄取到本机 active 索引；仅作配置/固件参考，不是厂商维修手册，不执行其中的 G-Code |
| Marlin Configurations 2.1.2.7 说明 | Creality Ender-3 S1、Elegoo Neptune 2/2S/2D 配置说明 | GPL-3.0；固定 commit `0f1288e5d270bc19d964515860300b3e260ed022`；<https://github.com/MarlinFirmware/Configurations/releases> | 2026-08-05 已审核并摄取到本机 active 索引；仅作版本化配置/引用依据，不执行刷写或控制动作 |
| Prusa 错误码 | 独立品牌结构化错误码候选 | GPL-3.0；<https://github.com/prusa3d/Prusa-Error-Codes> | 当前 `pending`，不得用于 Creality 诊断 |
| 人工审核演示案例 | 构造可重复的维修协作评测集 | 自有或明确授权 | 脱敏后入库，字段和审核人可追溯 |
| Open Repair Data | 后续候选案例来源 | CC BY-SA 4.0；<https://openrepair.org/open-data/downloads/> | 首版不直接作为诊断事实 |

## 明确排除

iFixit 内容即使可以通过公开页面或 API 访问，也不能默认作为本项目的索引或模型训练语料。其使用须遵守官方授权和服务条款；首版不接入。用户上传的说明书、照片和工单附件属于私有数据，不会因为进入本地系统就获得再分发或外发权限。

如果第三方许可证与仓库 Apache-2.0 不兼容，必须把该资料放在不随代码发布的私有演示数据目录，或仅保存来源链接、哈希和人工整理的事实摘要。
