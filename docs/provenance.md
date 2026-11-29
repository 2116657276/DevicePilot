# 数据与依赖可追溯性

## R10 当前状态

R10 已将 `applicable_firmware_families` 和 `applicable_firmware_versions` 作为来源/revision 的显式范围，v1 质量基线冻结为 32 个 revision、564 个 chunk/embedding，Prusa Buddy 仅作为独立有限覆盖语料使用。最新 v4 评测快照为 3 条 supported、47 条 coverage gap，质量和安全门禁通过但仍覆盖受限；v3 的 18/32 是独立历史快照。Sovol PDF 已完成独立解析和 citation 验收；RRF 三份固定资料已在独立报告中完成本地用途审核、摄取和隔离验收，但不进入 R10 分母。本机存在原件不等于已经生成索引事实。当前来源登记和评测证据见 [`../data/source-registry/README.md`](../data/source-registry/README.md)、[`R10-V4-COVERAGE-OPS.md`](R10-V4-COVERAGE-OPS.md) 与 [`eval/reports/generated/rrf/20260809T103017Z/report.json`](../eval/reports/generated/rrf/20260809T103017Z/report.json)。

## 来源登记字段

每个公开资料或演示案例使用稳定 `source_id`，并记录：

```text
source_id
title / publisher
canonical_url
retrieved_at
published_at / revision
license / terms_url
allowed_use
content_sha256
file_media_type / language
applicable_brands / models
knowledge_layer
document_type
parser / embedding_version
allow_external_processing
review_status / reviewer / reviewed_at
notes
```

哈希用于确认原件没有被静默替换，不等于许可证。许可证、适用型号和外发权限必须独立判断；来源变更时创建新的 revision，不覆盖旧记录。

### 受控模型外发策略（`knowledge-egress.v1`）

检索进入外部模型前，Go 知识适配器必须同时满足 revision `active`、来源 `review_status=approved`，并通过可见性与 actor 权限检查。已有的 `allow_external_processing=true` 仍是显式来源授权路径，适用范围和可见性检查不会被跳过。对于没有该显式开关的资料，只有下列更窄的例外允许受控外发：请求携带非空且真实存在、未 retired 的目录 `ProductModelID`；来源可见性必须为 `public`；并且 source、revision 或 chunk 的 `applicable_models` 至少有一项命中该目录型号的 model、family 或 alias（PostgreSQL 的 `knowledge_revision_models` 绑定也算有效命中）。

未解析或未知的目录 ID、空模型范围、通配符范围、型号不匹配、`pending/rejected` 来源、`internal/private` 来源和没有范围绑定的 firmware/generic 资料都不能通过该例外；它们只能返回空证据并由 Agent handoff。该策略只是在检索时增加受限的公开型号例外，不会修改 manifest 中的 `allow_external_processing`，也不会把资料自动变成厂商维修手册。策略变更必须升级 policy version 并重新执行 citation、外发和越权测试。

当前 R1 的固定 manifest 是 [`data/source-registry/creality-ender3-v2-readme.json`](../data/source-registry/creality-ender3-v2-readme.json)，对应 Creality Official Ender-3 V2 固定 commit 的 Markdown 原件，SHA-256 为 `e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff`。它只允许本机解析、Embedding、索引和引用，`allow_external_processing=false`；真实 smoke 已验证 active revision。24 个 approved active revision、497 个 chunk/embedding 是 R7 历史持久演示快照；本次审计读取的当前本机库为 37 个 active revision、630 个 chunk/embedding，原件对象位于 MinIO `devicecopilot-audit`。R2 的 Prusa 问题仍只是历史无结果/品牌隔离输入，不是活动资料；Prusa Buddy 故障码已作为独立有限语料 active，troubleshooting PDF 等候选仍不得生成 active revision。

2026-08-05 新增的公开资料使用固定 `knowledge_layer`：Klipper 通用文档为 `firmware_ecosystem`，CR-10/Ender-3 S1 配置为 `exact_model`，Elegoo Neptune 配置与 Marlin Neptune 说明为 `model_family`。15 个知识 manifest 已由管理员 `a6094f4c-654b-4dba-afaf-ce26dc3761d5` 审核为 `approved`，原件保存于 `data/raw/public/<source_id>/<revision>/<content_sha256>/`，并已摄取到本机 active revision。RRF 的两个固定 HTML 快照由同一管理员基于项目明确的个人非商业本地开发授权，按新的 source/revision/hash 建立 approved manifest；固定哈希为 `b67279ecebb0d87206481c9cb6d23379ff367dde3ee57912441d01b65be0c0ba` 和 `e93d87a61777629184b33329fc8a578ab91f3bf0a778bf01b9f4332bb31ade38`，只允许本地索引、引用和开发验证；三份 RRF 资料均 `allow_external_processing=false`，品牌/型号数组为空，因此不符合 `knowledge-egress.v1` 的目录型号例外。当前 12 个固定 Klipper revision 仍通过显式外发许可进入受控本机 DeepSeek 质量链路；其他 manifest 的字段仍保持 `allow_external_processing=false`，但 approved/public 且绑定已解析目录型号的资料只能按上一节的窄例外、经过范围命中后外发。批准用途不等于厂商维修手册，不执行 G-code、刷写或串口动作。旧的 pending/rejected 候选 manifest 仅保留可追溯历史，不进入 active 索引。

## 原始文件归档

默认策略是“原始文件本机保存，来源清单和哈希入库”。新增资料放在：

```text
data/raw/public/
data/raw/licensed-private/
data/raw/self-captured/
data/raw/rejected/
```

`data/raw/` 默认被 Git 忽略；`data/source-registry/` 保存严格 JSON 登记文件。原始文件路径建议采用：

```text
<source_id>/<revision>/<content_sha256>/<original_filename>
```

公开仓库可以提交许可证明确、体积很小的脱敏 fixture，但不能因为文件来自公开 URL 就自动提交完整原件。本轮下载的工作副本位于被忽略的 `raw-materials/`，后续新资料按 `data/raw/` 分类；MinIO 对象键和本地归档路径必须能通过 `source_id`、revision 和哈希互相定位。

图片额外记录：`creator`、`creator_url`、`landing_url`、`license_url`、`license_version`、`modifications`、`device_model`、`fault_class`、`capture_time`、`consent_or_rights`、`is_synthetic` 和 `review_status`。Openverse/Wikimedia 的搜索结果只作为候选索引，最终授权以单文件落地页为准。

## 引用和运行溯源

每个检索 chunk 关联 `source_id`、document revision、页码/章节、内容哈希、解析器版本和 Embedding 版本。每次 Agent run 关联模型名称、provider、schema 版本、工具注册表版本、输入/输出哈希、引用 ID、错误分类和代码版本。R5.1 已用 `agent_runs`、`tool_executions`、`retrieval_citations` 保存这些最小关联；R6.0 已通过 3 条真实观察样本验证这条持久化链路。只保存完成诊断所需的摘要，不保存提示词、思维过程或完整敏感输入。

R7 新增 `product_models` 规范化身份和四级 `knowledge_layer`。资料 provenance 必须同时记录关联型号 ID（或明确标记为固件生态/通用维修层）、品牌/型号族、覆盖等级和生命周期状态。本次审计读取到 Creality CR-10/Ender-3 S1、Elegoo Neptune、Prusa COREONE/MINI/MK3.5/MK4/XL、Sovol SV06/SV06 Plus 和 Voron V2.4 均为 `active/limited`，Ender-3 V2 为 `active/full`；没有独立审核的 source/revision/chunk 不得写入 active 检索或评测报告。

## 依赖溯源

`THIRD-PARTY-NOTICES.md` 记录运行库、生成器、文档解析器、OCR、Embedding 模型和外部资料。实现阶段发布前导出 Go module、Python uv、前端 lockfile 和容器镜像清单；对有修改的第三方代码记录上游版本、补丁原因和许可证通知。

## 发布前清单

- 所有索引资料有来源、版本、许可证、哈希和审核状态。
- 所有原始文件都能在本机 `data/raw/` 或 MinIO 中定位，且路径包含来源、版本和内容哈希。
- 引用 URL 能打开到登记的来源或经过授权的内部对象。
- 用户上传内容、真实工单、密钥和原始 API 响应没有进入公开仓库。
- 评测集不包含未授权长文本，报告已脱敏。
- Apache-2.0 只覆盖仓库自有代码，不误称覆盖第三方资料。
- OCR/模型外发记录有开关、原因、对象范围和供应商响应哈希。
- `data/raw/licensed-private/`、用户上传资料和未经授权的图片没有进入 Git、Docker 镜像或公开评测报告。

## 评测与发布溯源

每份检索或 Agent 报告必须同时记录 `dataset_version`、来源登记快照哈希、使用的 revision 集合、解析器和分块参数、Embedding 模型/版本、模型 provider/名称、工具注册表版本、数据库迁移版本、代码提交或构建版本、运行时间、失败样本和人工复核者。R5 Agent 报告目录固定为 `eval/reports/generated/r5-agent/<run-id>/`，故障矩阵为 `eval/reports/generated/failure-matrix/<run-id>/`；原始附件不复制进报告；如需展示内容，只保留脱敏摘要和可验证的引用 ID。

发布前将上述清单与 `THIRD-PARTY-NOTICES.md`、许可证扫描结果、容器镜像清单和 `data/source-registry/` 一起归档。任何缺少来源 revision、许可证、哈希或模型版本的结果只能标记为探索性结果，不能作为验收门禁或简历项目证据。

## 摄取、索引与引用

资料处理遵循以下可重建流程：

```text
来源登记
→ 下载或接收原始文件到 data/raw/
→ 获取许可和适用范围
→ 计算原件哈希与版本
→ MinIO 保存原始文件
→ 创建 document_revision
→ River 投递解析任务
→ Docling 本地解析
→ 生成文档中间表示
→ 质量门禁和重复检测
→ 标题层级与 token 感知分块
→ 本地 BGE-M3 Embedding
→ PostgreSQL tsvector + pgvector
→ 索引对账和引用可访问性检查
```

解析器输出统一的中间表示：标题、章节树、段落、列表、表格、图片占位、页码、原始顺序、文本置信度、解析器版本和原件哈希。表格保留列标题和行关系；图片文字只有经过 OCR 并记录来源和置信度后才能进入可检索正文。扫描或复杂布局资料使用独立 OCR 适配器，默认不把用户资料发送到外部服务。

正文为空、乱码比例过高、页码缺失、重复哈希、OCR 置信度低、表格损坏、型号无法识别、许可证未登记或原件哈希变化时，revision 进入 `needs_review` 或 `failed`，不能自动发布到 active 索引。Markdown、YAML、INI 和源代码不强行伪造页码，使用章节、chunk 序号和内容哈希作为定位。

每个 chunk 保留章节标题、品牌/型号、文档类型、版本、生效时间、页码、故障码、语言、chunk 序号、内容哈希和解析器版本，并能反向定位到原始 revision。查询先提取型号、品牌、故障码、文档类型、语言和版本，再应用审核状态、revision 状态和 ACL 过滤；关键词路径使用 PostgreSQL `tsvector`，向量路径使用匹配模型版本的 pgvector，最后以固定 RRF 合并并稳定去重。向量服务不可用时只降级为明确的关键词检索，不在应用层维护第二份索引事实。

Go 返回诊断前逐条校验 revision 状态、chunk 哈希、适用型号、访问权限、来源 URL 和版本信息。引用缺失或不匹配时，结果降级为“资料不足/需要人工”，Agent 不得自行编造页码、章节或链接。

解析、OCR、Embedding 和索引任务都带 revision、任务版本和幂等键。Worker 崩溃、重复消息或响应丢失时可以安全重试；超过次数进入人工重试队列。对账任务检查 MinIO 原件、revision 状态、chunk 数量、向量维度和 `tsvector` 是否一致。资料失效后停止新检索，但保留历史诊断的引用快照和审计信息。
