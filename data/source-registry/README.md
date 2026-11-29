# 来源登记

每个原始文件对应一个严格 JSON manifest，至少登记 `source_id`、标题、发布者、固定 URL、获取时间、revision、许可证、terms URL、允许用途、SHA-256、媒体类型、品牌/型号、`knowledge_layer`、文档类型、语言、`allow_external_processing`、可见性、审核状态和备注。`approved`/`rejected` 必须有 `reviewer_id` 与 `reviewed_at`。Go 会重新计算原件哈希；未经登记的文件不得上传 MinIO 或进入索引。

## 当前登记状态

截至 2026-08-09，目录中有 47 份 manifest。每份 manifest 都登记固件范围字段 `applicable_firmware_families`、`applicable_firmware_versions`；人工 approved manifest 具备独立的 `reviewer_id` 和 `reviewed_at`，AI reviewer 只记录 `local-ai-reviewer-v1` 和规则/输入哈希，不冒充人工审核。

- 原有 9 份 approved 是 `Creality / Ender-3 V2 / 4.2.7 mainboard` 切片：3 份 Creality Markdown、5 份 Marlin 上游 Markdown/INI，以及 1 份旧 Marlin Configurations Markdown。它们已导入本机 R2 演示库。
- `creality-ender3-v2-user-manual-2022-11-08.json` 是许可证待确认的官方 PDF，保持 `pending`。
- `prusa-buddy-error-codes.json` 已完成独立审核并进入 Prusa Buddy active 有限覆盖语料；`prusa-troubleshooting-pdf-2026-05-13.json`、MMU/SLA 错误码仍保持 `pending`，不能作为其他品牌证据。
- 新增的 Sovol、Voron 和 Prusa Buddy 文本资料已按固定 revision 登记；Sovol 两份 PDF 已在独立报告中完成 Docling、页码、1024 维 embedding 和 citation 验收并形成 active revision。RRF 固定 commit 的 CC0 README，以及两份经项目管理员确认个人非商业本地开发用途的 HTML approved manifest，均按 `reprap_firmware` 生态层独立 active；旧 HTML manifest 仍保留为 `rejected_quarantine` 历史记录，原始哈希和 terms 证据不丢失。

当前本机 active 索引共有 37 个 revision、630 个 chunk/embedding 和 12 个 River completed job；其中新增的 3 个 RRF revision 不属于 R10 分母。型号目录中有 12 个 active 型号：Creality CR-10、Ender-3 S1、Ender-3 V2，Elegoo Neptune，Prusa COREONE/MINI/MK3.5/MK4/XL，Sovol SV06/SV06 Plus，以及 Voron V2.4；Ender-3 V2 为 `active/full`，其余为 `active/limited`。Neptune 的固件范围为 `mixed`，无法唯一确定固件时必须降级或转人工。R10 v1 冻结评测仍使用增加 Sovol PDF 前的 32/564 快照。

当前 R1 主 fixture 是 [`creality-ender3-v2-readme.json`](creality-ender3-v2-readme.json)，对应 `raw-materials/creality/ender-3-v2/.../markdown/README.md`，SHA-256 为 `e40661a75ccff0692119825fc812efe909d18b5b14de87763a6ce92927e6bbff`。旧的 [`r1-marlin-ender3-v2-readme.json`](r1-marlin-ender3-v2-readme.json) 仍保留作为历史/独立 approved revision，不再称为当前主 fixture。

## 原始文件位置

项目约定使用以下分类；原始内容默认不提交 Git：

```text
data/raw/public/
data/raw/licensed-private/
data/raw/self-captured/
data/raw/rejected/
```

本轮已下载的工作副本实际保存在被忽略的 `raw-materials/`，路径包含来源、revision 和文件类型。新增资料应先固定 tag/commit 或发布日期，再计算 SHA-256、确认许可证和适用型号，最后创建新 manifest；不得覆盖旧 revision。

## 固件范围字段

规范值固定为 `marlin`、`klipper`、`prusa_buddy`、`reprap_firmware`。来源和 revision 的固件族/版本必须与品牌、型号和文档层级一致；检索顺序为品牌/型号解析、固件族匹配、分层召回和 citation 校验。Marlin、Klipper、Prusa Buddy 和 RepRapFirmware 是固件生态或项目，不得当作硬件品牌互相替代。

## 导入边界

当前受控入口为 `cmd/ingest` 和 `scripts/r2-ingest-approved.sh`。它们只接收本地文件，不根据 URL 自动下载；Go 先把原件写入 MinIO，再在 PostgreSQL 事务中登记 source/document/revision、审计和 River 任务。管理员知识库 HTTP 路径已经支持来源登记、列表、详情、retry 和 revoke；缺少 MinIO/数据库依赖时返回明确的 `dependency_unavailable`，不会把正常路径伪装成 `501 knowledge_not_ready`。

许可证不明的 PDF、仍为 `pending` 的 Prusa 文件、RRF 旧 `rejected_quarantine` manifest、源码、固件 ZIP、归档和未审核图片不得进入当前活动索引。用户上传资料默认只在权限范围内本地处理，不自动发送到百度云 OCR 或外部模型。已批准的配置资料仍不得被解释为刷写、串口控制或自动维修指令。
