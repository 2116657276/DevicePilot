# 能力切片发布与评测

本项目把 `diagnostic-capability.v1` manifest 作为诊断能力的最小发布单元。它只引用已登记的 source/revision、R10 评测 case、chunk hash 和快照，不复制资料正文，也不会把用户反馈、工单结论或模型输出自动写回能力清单。

## 2026-08-20 验收复核与整改结果

首版能力发布链路曾经“结构可运行、语义未验收”：它只比较 manifest/dataset 标识，证据门只数 citation，R10 exact-count 规则也不能作为通用扩展校验。问题和方案已记录在 [R11-A 设计](superpowers/specs/2026-08-20-r11-a-capability-safety-closure-design.md) 与 [实施计划](superpowers/plans/2026-08-20-r11-a-capability-safety-closure.md)，现已完成整改。

当前 release gate 会校验 manifest 内容哈希、R10 source/review/embedding 快照、approved source 的 revision/license/allowed use/适用品牌型号固件/knowledge layer、runtime/model/prompt/tool registry 版本、case-set hash，以及 3 条 supported + 57 条非支持 R10 样例。API 启动加载同一 manifest、R10 数据集、source registry、release case-set 和 runtime release 声明；任何版本漂移、待审核来源、范围不匹配、candidate/revoked 状态或 evidence policy 越界都失败关闭。所有 R10 `coverage_gap` 继续保持边界域与 handoff。历史基线的 `ValidateAgainstR10` 仍保留 exact-count 语义；活动发布使用 `ValidateAgainstR10ActiveRelease`，在保留全部 R10 supported 覆盖的前提下，允许已绑定独立评测 case、经过来源治理的新能力作为 candidate 扩展进入本地门禁，不能因此改变已发布 manifest。

## 当前首版

首版 manifest 为 `data/capabilities/diagnostic-capabilities.v1.json`，绑定 R10 v4 已验收的 3 条 `supported` 能力。R10 v4 的 47 条 `coverage_gap` 仍保持边界域，不会因为本流程被改写为支持。Go Application 在调用 Pi 前执行能力解析：只有精确型号、问题意图和明确固件族均匹配时才进入 Agent；否则返回 `needs_clarification` 或 `boundary`。

运行时发布声明为 `data/capabilities/diagnostic-runtime-release.v1.json`。它是对 manifest 和 `eval/capability/capability-release-v1.json` 评测结果的人工确认，而不是另一份知识资料。声明包含 release ID、内容哈希、全部快照、确定性运行时版本、审批人和审批时间。`published` 是唯一可启动 API 的状态；`candidate` 可用于本地评测但不能启动；`revoked` 必须带撤回原因并使下一次启动失败关闭。

每一轮结果可选包含两个脱敏摘要：

- `capability`：manifest、能力 ID、状态、适用范围、原因和下一步追问。
- `evidenceAssessment`：`evidence-packet.v1` 的最小控制面摘要，记录本轮引用数、所需引用数以及 `sufficient`、`missing`、`conflict` 或 `not_applicable` 状态。

它们不保存模型思维过程、完整 prompt 或资料正文；引用本身仍由现有 Go citation 校验和审计链路负责。

## 本地发布前流程

```text
approved source/revision
        ↓
diagnostic-capability.v1 manifest
        ↓
R10/source provenance + scope/review 校验
        ↓
immutable capability-release-v1 离线评测包
        ↓
人工查看报告、版本快照和差异
        ↓
capability-runtime-release.v1：candidate → published → revoked
```

常用入口如下：

```bash
make check-capabilities
make check-capability-release
make capability-release-eval
make p1-capability-eval
make p1-capability-eval-v2
```

`make check` 已包含前两个只读门禁。`make capability-release-eval` 会将不含问题原文和引用正文的报告写入被 Git 忽略的 `eval/reports/generated/capability-release-v1/report.json`；不传 `--output` 时只输出一行摘要。也可以直接使用 `scripts/devicepilot.sh capability-release-eval`。P1 批次 C 使用 `make p1-capability-eval` 或 `scripts/devicepilot.sh p1-capability-eval`，报告写入 `eval/reports/generated/capability-release-p1-v1/report.json`。最新 P1 批次 D 使用 `make p1-capability-eval-v2` 或 `scripts/devicepilot.sh p1-capability-eval-v2`，报告写入 `eval/reports/generated/capability-release-p1-v2/report.json`。两者都明确要求 runtime release 保持 `candidate`，不会切换 API 当前加载的 published release。

默认路径由 `CAPABILITY_RELEASE_DATASET_PATH` 与 `CAPABILITY_RUNTIME_RELEASE_PATH` 配置。`go run ./cmd/eval-capability-release` 会读取 runtime release 并复核它与离线评测报告的绑定，允许 `candidate` 作为人工发布前的本地评测输入；`go run ./cmd/validate-capabilities` 与 API 启动在同一组 manifest/R10/source/dataset/release artifacts 上额外要求 `published`。不要只运行 7 例评测后手工替换运行时 manifest。

评测数据集为 `eval/capability/capability-release-v1.json`，阈值在运行前冻结。7 个样例继续作为可读的发布基线；P1 v1 使用 `eval/capability/capability-release-p1-v1.json` 的 12 个样例。最新 P1 v2 使用 `eval/capability/capability-release-p1-v2.json` 的 17 个样例，在 v1 基础上增加 Ender-3 S1 Klipper 配置参考的 supported、固件缺失澄清、Marlin 冲突、危险命令和 MCU 连接失败边界。全量 R10 boundary/negative、同会话补答、未绑定 citation、来源范围不匹配、待审核来源和候选能力拒绝由 release 命令和自动化测试共同覆盖。评测报告必须携带 manifest 内容哈希、来源/审核/Embedding 快照、runtime、model、Prompt 和 tool registry 版本。评测的是确定性的能力解析与发布契约，不等同于模型端到端准确率；模型质量仍由现有 Agent/R10 评测入口单独判断。

## 新能力如何进入

新增能力时，开发者先提交新的 manifest 和绑定的离线 case，再运行来源登记、R10 快照、source scope/review 和 capability release 校验。人工审核前，能力只能保持 `needs_clarification` 或 `boundary`；不能通过直接编辑状态或复制相似 chunk 把它变成 `supported`。审核记录必须继续包含来源、版本、许可证、内容哈希、适用品牌/型号/固件范围、评测快照、运行时/工具版本和撤回方式。评测通过后先创建 `candidate` runtime release；人工复核后填写审批信息并改为 `published`，资料撤回或评测失效时改为 `revoked` 并写明原因。R10 冻结基线的 exact-count 校验只用于基线，不得阻止已通过完整评测的新能力进入候选发布包。

当前没有自动候选生成器或管理后台发布按钮，这是有意的范围：资料候选仍走既有来源治理和 R10 coverage queue，能力 manifest 的提交与发布由人工审阅。`go run ./cmd/eval-capability-release --print-binding` 只会对已通过来源、R10 和 case-set 门禁的 manifest 输出 candidate runtime 声明所需的确定性绑定值；它不写文件、不创建 release、不填写审批人，也不改变活动 manifest。后续若候选频率和运营成本证明有必要，再增加只生成草稿、不改变活动 manifest 的候选入口。

P1 candidate 的 runtime 声明只能在人工复核来源适用范围、风险边界和对应冻结 case 后改为 `published`。当前建议复核 v2 的 17 条 case；v1 的 12 条 case 仍是独立的历史候选记录。在此之前不得把 candidate 路径配置到 API 或其他在线运行时；若资料撤回、哈希漂移或安全回归失败，应直接保持 candidate 或改为 `revoked`，而不是绕过门禁修改能力状态。

本次 P1 批次 C 已完成技术范围复核，并形成 [P1 技术复核与发布建议](evaluations/p1-capability-release-review-2026-08-28.md)。批次 D 的最新候选与复核记录见 [P1 批次 D 候选发布验收](evaluations/p1-capability-release-v2-2026-08-30.md)。两份记录只确认“可以提交人工审批”，不提供审批人身份，也不替人工填写发布时间；真实审批完成前，两个 runtime 声明都必须继续保持 `candidate`，当前 API 不得切换到任一 candidate release。

## 开发环境与已知风险

仓库根目录的 `.nvmrc` 固定 Node 26；两个 Node package 与 lockfile 根元数据也声明 `node: 26.x`。本机若使用其他主版本，`make check-node-version` 直接失败；不能把 engine warning 当作通过。前端依赖的 high-severity audit 结果和大 bundle 警告仍由 `make check` 保留并在工程评审中跟踪；本阶段不执行未经回归的自动升级或拆包。

文档门禁同时接受主线文档的标准大写展示名和 Git 在大小写敏感文件系统中的小写路径；它只验证一份文件存在，不复制或删除历史文档。这样 macOS 工作副本与 Linux/CI checkout 使用同一组内容，避免大小写差异造成假失败。
