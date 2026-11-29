# 能力产品闭环设计

- 日期：2026-08-20
- 状态：已获授权执行
- 前置：R11-A 的 capability manifest、R10 冻结基线、有界会话与 evidence packet 已存在

## 目标

在不扩大 R10 v4 承诺域、不引入新基础设施或自由多 Agent 的前提下，完成三个连续阶段：让运行时只接受完整且人工发布的能力包；让用户基于已登记设备看见可支持的能力并开启独立诊断；让本机运行面能统计能力、证据和安全交接结果。

## 不变边界

- Go 继续是唯一业务控制面和写入者；Pi 仍只能通过 `knowledge.read.v1` 读取证据。
- 当前 3 条 supported 与 R10 v4 的 coverage gap/negative 边界不变，不能因本设计扩大覆盖。
- 不新增 Redis、Qdrant、队列、数据库表、真实设备控制、自动发布、自动知识写回或管理后台。
- 发布动作保持人工审核的 Git 工件变更；候选和撤回都必须使线上运行时失败关闭，而不是静默切换。
- 只增加最小的行为测试：每个跨边界约束至少一条，复用现有测试文件和 fixture；不为展示细节堆叠快照测试。

## 阶段一：完整能力发布包与失败关闭

新增仓库内 `capability-runtime-release.v1` 工件，作为运行时的发布声明。它绑定 manifest ID、manifest 内容哈希、release case-set hash、R10/source/review/embedding 快照、deterministic runtime/model/prompt/tool registry 版本，以及人工审批信息。状态只能是 `candidate`、`published` 或 `revoked`；API 只接受带完整审批信息的 `published` 工件。

API 启动按以下顺序读取并校验：manifest、R10 冻结数据、source registry、release evaluation dataset、runtime release 工件。校验既有 R10/source 绑定，也验证 evaluation dataset、阈值、全量 case 结果、内容哈希和 runtime release 声明一致。任一缺失、漂移、候选或撤回状态均终止启动。`validate-capabilities` 使用同一套校验，以免命令、评测和运行时三套事实分离。

`candidate → published → revoked` 不需要后台或数据库。候选工件可被本地校验，但不能启动 API；人工复核评测报告后在受审查的变更中填写审批人/审批时间并切为 `published`；撤回时改为 `revoked` 并记录原因，下一次启动立即失败关闭。该设计的目的不是实现发布平台，而是让人工发布语义可执行、可审计、可回滚。

## 阶段二：真实设备上的能力范围与新诊断入口

新增只读公开接口 `GET /v1/devices/{deviceId}/diagnostic-capabilities`。它先按当前 actor 权限读取设备，再从当前已发布 manifest 返回仅与该设备品牌/精确型号匹配的 supported capability 摘要。摘要只含 capability ID、intent、firmware family、knowledge layer 和 risk level；不返回来源正文、内部规则、证据片段或未发布候选。

前端诊断工作台不再用 `DEMO_PRODUCTS` 自动创建设备。用户从已有设备中选择，或明确填写品牌和型号登记新设备；选择设备后读取并展示该设备的已发布能力与固件限制。没有设备或没有匹配能力时，页面仍允许展示边界说明，但不会伪造可诊断能力。已有 session 时提供“开始新的诊断”动作，它只清空前端会话选择、当前结果、草稿和流游标，保留当前设备；新的用户提问才创建新的持久 session。

## 阶段三：最小运营可见性

HTTP Prometheus 注册表新增低基数计数器：诊断能力状态、证据评估状态、是否人工交接。标签只能来自有限枚举，不能包含用户 ID、设备 ID、会话 ID、问题、引用正文或模型输出。指标在 Go 已完成结果验证并准备返回客户端后记录，因此不会把 Pi 候选输出当成业务事实。

文档同步说明：runtime release 工件的人工发布/撤回方式、设备能力目录的公开范围、v3 内部 Agent 契约，以及新增指标的语义。阶段状态将写入主路线图和当前优先级，明确该阶段没有扩大知识覆盖，也没有证明端到端真实模型质量。

## 数据流

```mermaid
flowchart LR
    A["approved source / R10 / manifest"] --> B["release evaluation dataset"]
    B --> C["runtime release: candidate/published/revoked"]
    C -->|"published + hashes match"| D["Go API startup"]
    D --> E["device capability catalog"]
    E --> F["new or continued diagnosis"]
    F --> G["capability / evidence / handoff metrics"]
```

## 验收标准

1. 同一完整发布包可被 `validate-capabilities`、release evaluator 和 API 启动复核；candidate、revoked 或版本漂移都不能通过运行时校验。
2. 所有 R10 非支持样例在 `SendDiagnosticMessage` 路径仍不会调用 Pi；保留一个全量循环回归，而不是为每个样例复制测试。
3. 有权限的用户只能读取自己可见设备的公开 supported capability 摘要；前端不再依赖演示型号自动创建设备，并可显式开始新诊断。
4. `/metrics` 能展示新增的受控诊断结果指标，且不暴露高基数或用户内容。
5. OpenAPI、生成类型、Go、Pi Runtime、前端和现有 `make check` 均通过；若环境或既有改动导致门禁失败，停止并报告实际阻塞。
