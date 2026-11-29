# 文档摄取、索引与引用

R10 当前资料范围以 32 个 revision、564 个 chunk/embedding 的 v1 冻结基线评测；资料覆盖 Creality、Elegoo、Prusa Buddy、Sovol 和 Voron 的受控固件切片。`applicable_firmware_families`/`versions` 由 Go 控制面在品牌/型号后过滤；Prusa Buddy 只匹配 Prusa，Sovol/Voron/RRF 不跨品牌使用。Sovol PDF 已完成独立解析和 citation 验收但不进入 R10 分母；RRF 三份固定候选已独立按 `firmware_ecosystem + reprap_firmware` active，同样不进入 R10 分母，Prusa MMU/SLA/PDF 和旧 RRF HTML quarantine 仍不作为跨品牌资料。当前 R10 评测与性能证据见 [`r10-v4-coverage-ops.md`](r10-v4-coverage-ops.md)。

## 当前实现状态

R1/R2 的文本摄取、BGE-M3 embedding、PostgreSQL `tsvector + pgvector` 混合检索和引用校验已经在固定 Creality/Marlin Ender-3 V2 切片上通过；R1 主 fixture 与持久 R2 资料状态见 [`docs/progress-audit.md`](progress-audit.md)。管理员 multipart 上传、retry 和 revoke HTTP 已在 R5.3 实现，新增资料仍必须经过来源/许可证/型号审核后才进入活动索引。R7 已增加 `product_models` 注册表和 `exact_model`/`model_family`/`firmware_ecosystem`/`generic_repair` 分层检索代码，并已将 15 个 Klipper/Marlin Configurations 知识文件摄取到 Creality/Elegoo active 型号切片；Prusa YAML/PDF、图片 OCR、Reranker 和外部 OCR 仍未进入当前活动索引。R2 中的 Prusa 问题仅是无结果/品牌隔离测试输入，不是活动语料。

## 设计原则

知识库只索引已登记、许可证明确、适用范围可判断的资料。原始文件不可覆盖，文档 revision 不可变；解析、分块和 Embedding 是可重建的派生步骤。检索结果必须能够追溯到文档、revision、章节、页码、chunk 哈希和原始链接，无法追溯时禁止在回答中作为证据使用。

## 摄取流程

```text
来源登记
→ 下载或接收原始文件到 data/raw/
→ 获取许可和适用范围
→ 计算原件哈希与版本
→ MinIO 保存原始文件
→ 创建 document_revision
→ River 投递解析任务
→ Docling 本地解析
→ 复杂/扫描资料走 Unlimited-OCR 适配器
→ 生成文档中间表示
→ 质量门禁和重复检测
→ 标题层级与 token 感知分块
→ 本地 BGE-M3 Embedding
→ PostgreSQL tsvector + pgvector
→ 索引对账和引用可访问性检查
```

### 来源登记和原件

登记文件至少包含来源名称、发布者、URL、获取时间、版本或发布日期、许可证、允许用途、内容哈希、适用品牌/型号、文档类型、语言、是否允许外发、审核人和备注。MinIO 对象键包含 `source_id/revision_id/hash`，不以用户文件名作为唯一标识。相同哈希不重复摄取，但不同来源的相同内容仍需保留来源关系。

原始文件默认落在 `data/raw/`：公开资料位于 `public/`，只能本机使用的资料位于 `licensed-private/`，自采图片位于 `self-captured/`，审核拒绝资料位于 `rejected/`。`data/raw/` 默认不提交 Git；只有来源登记、哈希、许可证和少量明确可公开的 fixture 进入仓库。下载脚本不得把网络结果直接写成 active revision，必须先经过来源登记和审核。

当前 active 索引还包含 Prusa Buddy 的独立有限语料、Sovol SV06/SV06 Plus 与 Voron V2.4 的受控配置或固件生态资料；RRF 三份资料仅限 `firmware_ecosystem + reprap_firmware`，不绑定品牌或型号。完整固件源码、LCD 二进制资源、Prusa MMU/SLA 与 troubleshooting PDF 等 pending 候选、许可证不明的厂商 PDF 和论坛内容不自动进入 RAG。公开图片先经过落地页、作者、许可证、适用范围和重复检查；图片内容只作为 OCR/视觉辅助证据，不直接作为维修事实。

### 文档中间表示

解析器输出统一的中间表示：文档标题、章节树、段落、列表、表格、图片占位、页码、原始顺序、文本置信度、解析器版本和原件哈希。表格保留列标题和行关系，不能只拼成失去语义的空格文本。图片中的关键文字要经过 OCR 才能进入可检索正文，并标记 OCR 来源和置信度。

Docling 是默认本地解析器，优先使用原生 PDF/DOCX 文本。Unlimited-OCR 只作为独立适配器处理扫描或复杂布局，默认不发送用户上传资料到百度云；管理员必须在来源登记上明确允许外发，且保留请求范围、返回哈希和服务版本。

### 质量门禁

以下情况进入 `needs_review` 或 `failed`，不能自动发布到活动索引：正文为空、乱码比例过高、PDF 页码缺失、重复哈希、OCR 置信度低、表格结构损坏、型号无法识别、许可证未登记或原件哈希变化。Markdown、YAML、INI 和源代码等非分页资料不强行伪造页码；它们只使用章节、chunk 序号和内容哈希作为可审计定位。人工审核可以批准、修订元数据或退回重解析，并留下审计事件。

## 分块和元数据

第一版采用层级与 token 感知分块，保留章节标题、产品型号、文档类型、版本、生效时间、页码、故障码、语言、chunk 序号、内容哈希和解析器版本。块大小以 Embedding 模型上下文和检索命中率为依据，不能仅按固定字符数切断表格或故障码条目；具体参数通过评测集冻结后记录。

每个 chunk 必须能反向定位到原始 revision。引用展示只读取经权限过滤的 chunk 文本和来源链接，不把内部对象键、未授权附件或原始用户资料直接暴露给其他用户。

## 混合检索

查询先提取型号、品牌、故障码、文档类型、语言和文档版本，再应用审核状态、revision 状态和 ACL 过滤。关键词路径使用 PostgreSQL `tsvector`，向量路径使用匹配模型名/版本的 pgvector 近邻查询；每路候选数为 `max(limit*4, 20)`，上限 200，二者使用 `k=60` 的 RRF 合并并按 chunk ID 稳定去重排序。没有向量时走关键词路径；文本查询向量服务不可用时只降级为明确的关键词检索，章节查询不调用 Embedding 服务。首版不引入独立向量数据库，也不在应用层维护第二份索引事实。

Embedding 使用本地 BGE-M3，记录模型名称、版本、维度和归一化方式。模型切换必须产生新批次，离线评测确认 Recall@K、MRR、nDCG 和型号过滤正确率后再切换活动索引。可选 reranker 只能在评测证明有收益时增加，并需要新的 ADR 或更新现有 ADR。

## 引用校验

Go 在返回诊断前逐条校验引用：revision 存在且状态允许、chunk 哈希一致、适用型号匹配、用户有资料访问权限、来源 URL 和版本信息完整。引用缺失时将结果降级为“资料不足/需要人工”，不让 Agent 自行编造页码、章节或链接。

## 重试、对账和撤销

解析、OCR、Embedding 和索引任务都带 revision、任务版本和幂等键。Worker 崩溃、重复消息或响应丢失时可以安全重试；超过次数进入人工重试队列。对账任务检查 MinIO 原件、revision 状态、chunk 数量、向量维度和 tsvector 是否一致。资料失效后停止新检索，但保留历史诊断的引用快照和审计信息。
