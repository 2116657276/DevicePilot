# 数据来源与产品范围

## R10 当前资料快照

截至 2026-08-10，R10 v1 冻结分母仍为 32 个 active revision、564 个 chunk/embedding；最新 v4 评测为 3 条 supported、47 条 coverage gap，supported Recall@10=1、gap 零命中、负向门禁失败为 0，citation 4/4 可访问，1000 次/固件切片性能批次失败 0，整体质量通过但覆盖受限。v3 的 18/32 是独立历史快照，不与 v4 混算。Prusa Buddy、Sovol 和 Voron 保持独立固件/型号范围；RRF 三份固定资料均按 `reprap_firmware` 生态层独立 active，旧 HTML quarantine 记录仍保留。Sovol PDF 和 RRF 均不进入 R10 分母；最新 RRF 报告为 `eval/reports/generated/rrf/20260809T103017Z/report.json`。

## 当前产品切片

当前 active 范围已经扩展为 Creality、Elegoo、Prusa Buddy、Sovol 和 Voron 的受控型号/固件切片。Ender-3 V2 为 full 演示主切片；CR-10、Ender-3 S1、Neptune、Sovol 和 Voron 主要是 limited 配置/固件生态参考，不能描述为完整厂商售后覆盖。RRF 三份资料只作为 `reprap_firmware` 生态层证据，不能绑定品牌型号；旧 HTML quarantine 资料不进入索引。

24 个 revision、497 个 chunk/embedding 是 R7 历史演示快照；R10 v1 冻结范围为 32/564，本次审计读取的当前库为 37/630，来源目录有 47 份 manifest。管理员已在固定 source/revision/hash 上批准 12 个 Klipper revision 进入受控 DeepSeek 质量链路；外部请求最多携带 3 个获准片段、citation 和脱敏评测问题。RRF、用户上传资料、内部案例和未批准来源仍默认不外发。

### 数据量结论

当前数据规模已经足够支撑简历项目展示：它可以证明多品牌/多型号身份解析、资料层级降级、混合检索、引用校验、Agent handoff 和安全边界。它还不足以证明真实维修准确率、厂商认证覆盖或生产 SLA，因为新增型号主要是配置/固件参考而非完整服务手册。后续优先级应转向真实 revision/chunk 绑定和多品牌评测；除非评测暴露明确知识缺口，否则暂不继续无目标下载资料。

## 已登记来源

### Creality 与 Marlin

- Creality Ender-3 V2 仓库：<https://github.com/CrealityOfficial/Ender-3V2>，固定提交 `88a603b396d09607f4b25bf1bd1c5881092380c`。
- Marlin Configurations：<https://github.com/MarlinFirmware/Configurations/releases>，固定 `2.1.2.7`，提交 `0f1288e5d270bc19d964515860300b3e260ed022`。
- Marlin 上游：<https://github.com/MarlinFirmware/Marlin/releases>，固定 `2.1.2.7`，提交 `3b8ab730b259e1388646050855aa133c85a077cb`。

当前只把 Markdown、INI、CFG 等可解释文本纳入索引；完整源码、固件 ZIP、字库、LCD 图片和二进制资源位于 `raw-materials/excluded/`，不进入 RAG。通用资料标记为 `firmware_ecosystem`，具体型号资料标记为 `exact_model` 或 `model_family`。

### Prusa 范围与候选

Prusa Error Codes 仓库 <https://github.com/prusa3d/Prusa-Error-Codes> 的 Buddy YAML 已作为独立、有限的 `prusa_buddy` 资料进入 active，只能用于 Prusa 型号，不能回答 Creality 设备问题。Prusa troubleshooting PDF 以及 MMU/SLA 候选仍保持 `pending`，因为当前没有完成再利用许可核验。

### 本轮新增的公开候选资料（2026-08-05）

本轮只下载许可证和版本能够明确定位的开源仓库文本，没有抓取厂商 PDF、论坛页面或图片搜索结果。原件位于 `data/raw/public/`，每个文件的 manifest 位于 `data/source-registry/`；15 个知识文件已审核为 `approved` 并摄取到 active revision，2 个许可证原件仅作溯源证据，不作为知识 chunk。

| 来源 | 固定版本 | 内容 | 资料层级 | 适用范围 | 当前状态 |
| --- | --- | --- | --- | --- | --- |
| [Klipper3d/klipper](https://github.com/Klipper3d/klipper) | `9c1ae230eaebd5ec4df76d5a87537e2f35defab0` | Overview、Config Reference、G-Codes、FAQ、Installation | `firmware_ecosystem` | Klipper 通用知识 | `approved/active` |
| [Klipper3d/klipper](https://github.com/Klipper3d/klipper) | 同上 | `printer-creality-cr10-2017.cfg` | `exact_model` | Creality CR-10 | `approved/active` |
| [Klipper3d/klipper](https://github.com/Klipper3d/klipper) | 同上 | `printer-creality-ender3-s1-2021.cfg` | `exact_model` | Creality Ender-3 S1 | `approved/active` |
| [Klipper3d/klipper](https://github.com/Klipper3d/klipper) | 同上 | `printer-elegoo-neptune2-2021.cfg`、`printer-elegoo-neptune3-pro-2023.cfg` | `model_family` | Elegoo Neptune | `approved/active` |
| [MarlinFirmware/Configurations](https://github.com/MarlinFirmware/Configurations/releases) | `2.1.2.7` / `0f1288e5d270bc19d964515860300b3e260ed022` | Ender-3 S1 README、Neptune 2/2S/2D README 和 USB 说明 | `exact_model` / `model_family` | Creality Ender-3 S1、Elegoo Neptune | `approved/active` |

Klipper 和 Marlin Configurations 仓库页面均声明 GPL-3.0；本项目只把这些原件作为经过审核的本地索引和引用依据，不把配置文件当成厂商维修手册，也不执行其中的 G-Code、固件刷写或打印机控制动作。固定 Klipper 配置已由管理员在固定 revision/hash 上登记为允许受控本机 DeepSeek 质量链路外发；RRF 三份资料仅允许本地索引、引用和开发验证，`allow_external_processing=false` 且没有型号范围，不会进入外部模型 payload。其他资料和所有用户资料的 manifest 开关也保持 `false`；只有 `knowledge-egress.v1` 定义的 approved/public、目录型号已解析且模型范围命中的公开资料例外可以被裁剪后外发。RRF 仍只作为 `reprap_firmware` 生态证据，不绑定品牌/型号，也不进入 R10 分母。

外发判断遵循 `knowledge-egress.v1`。除来源显式 `allow_external_processing=true` 外，只有已解析的非空目录型号、`approved/public` 来源以及 source/revision/chunk 至少一层明确命中该型号（或 PostgreSQL 的 revision-model 绑定）时，才允许裁剪后的证据进入外部模型；通配符范围、未绑定的通用固件资料、RRF、用户资料、内部案例、未审核来源和型号冲突结果仍禁止外发。

本轮新增 15 个知识文件和 2 个许可证原件，合计约 448 KB。数量足以验证第二品牌和多型号的检索隔离、型号解析和证据降级，但还不能据此宣称 Elegoo 或 Creality 其他型号已经完成完整售后覆盖。R7 下一步必须建立独立的多品牌评测集和真实 revision/chunk 绑定。

### 人工审核案例

首版案例只能来自公开资料推导的演示数据或明确授权、脱敏的维修记录。案例必须记录设备上下文、现象、故障码、证据 revision、审核人和审核时间；未经审核的工单原文不进入知识库。

## 可获得的数据量级（规划估算）

以下是公开仓库和数据页的规划量级，不是当前已索引规模，也不代表所有文件都适合 RAG：

| 来源 | 公开量级 | 本项目处理方式 |
| --- | ---: | --- |
| Marlin Configurations `2.1.2.7` | 约 1,094 个文件、约 119 MB 原始字节 | 只挑目标机型的配置/说明文本 |
| Marlin 固件源码 `2.1.2.7` | 约 2,863 个文件、约 33 MB | 首版不整体摄取，必要时按文件建立独立 revision |
| Prusa Error Codes | 约 29 个文件、约 184 KB | 等 YAML 解析和品牌过滤门禁完成后独立导入 |
| Open Repair | 约 305,649 条记录；单个 CSV 约 58.5 MB | 只作故障分类参考，不作为 3D 打印机事实 |
| Wikimedia/Openverse 图片 | 数百级候选 | 逐文件核验作者、落地页和许可证，不按搜索结果数量直接使用 |

排除人工拍摄和人工案例后，现实可用的官方文本通常是 10—30 MB；图片可用规模取决于逐文件许可核验，预计几十到低几百张。公开数量足以验证来源登记、版本化摄取和检索工程，但不足以证明真实维修覆盖率。

## 目录和获取规则

原始资料默认保存在 `data/raw/`；本轮工作副本保存在被忽略的 `raw-materials/`。以下分类按需创建，当前仓库只保留 `data/raw/.gitkeep`，避免空目录被误认为已有数据：

```text
data/raw/public/
data/raw/licensed-private/
data/raw/self-captured/
data/raw/rejected/
```

路径使用 `source_id/revision/content_sha256/original_filename`，不使用下载文件名作为唯一标识。每个文件都要记录固定 URL、revision、许可证、terms URL、SHA-256、媒体类型、适用品牌/型号、外发权限和审核状态。下载工具只负责获取和校验，不直接写业务数据库。

## 图片资料原则

图片首版只用于 OCR、证据展示和辅助评测，不训练新的视觉模型。候选图片必须登记作者、落地页、许可证 URL、设备型号、故障类别、来源时间和授权状态；结果标记为 `observed_evidence` 或 `synthetic_fixture`。图片识别结果不能直接改变工单状态、执行维修动作或承诺保修。

## 明确排除

- iFixit：公开可访问不等于允许本项目索引或 AI 训练，首版不抓取。
- Open Repair：首版不作为桌面 3D 打印诊断事实。
- 用户上传 PDF/DOCX/照片：只在当前权限范围内本地处理，默认不外发。
- 许可证、型号或版本不清晰的论坛、博客、搜索结果和图片：先进入 `pending`/`rejected`，不得进入活动索引。

所有来源变化、许可证变化、解析器升级和索引重建都要产生新的 revision 或 provenance 记录。项目不能声称拥有真实企业数据、真实用户量或维修收益。
