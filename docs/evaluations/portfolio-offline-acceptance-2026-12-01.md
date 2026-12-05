# DevicePilot 发布版离线验收（2026-12-01）

验收基线为 `v1.0-portfolio @ d8dab2309b8eeafc84d5e493a8bc07385beb74d9`。隔离 OrbStack 使用真实 PostgreSQL 17/pgvector、MinIO、River、Docling 2.117.0 和 BGE-M3。生成式请求全部走本地 Pi Fixture。API、PostgreSQL 和检索 harness 各为 2 vCPU，内存配额分别为 1、2 和 1 GiB。

**结论为验收未通过。** 随版 Voron 导入器拒绝冻结资料，隔离导入后支持题仍因引用绑定失败转人工，停压连接恢复也未达到验收条件。

## 已验证场景

- Python 41/41、Pi 153/153、Web 单测 58/58，发布扫描通过。含中文工作路径的 Playwright 启动失败，ASCII 路径复查 Mock E2E 5/5、视觉回归 9/9。宿主 Go 1.27.3 扫描报 1 项可达标准库问题，发布工具链 Go 1.26.11 复查报告 0 项可达。
- 空库迁移、0020 带数据升级至 0021、重复迁移和 9 项真实 PostgreSQL 集成通过。合成 PDF 全链路生成 1 个切块、1 条 1,024 维向量，命中第 1 页引用，错误型号和错误固件均无命中。
- 真实附件上传到可引用、角色隔离、SSE 按 `Last-Event-ID` 补发和 8 并发同键重放通过。边界题零 Provider 调用。River 六次 Worker 中断均在第二次尝试完成，恢复约 18.8–25.5 秒。缺对象取消、事务失败的对象回滚、孤儿对账和 20 并发同键只产生一个附件通过。
- 桌面和窄屏通过合成草稿后的真实 API 人工确认与工单流转，确认前无正式编号，确认后仅生成一个编号和一条确认审计。诊断响应中的草稿由测试注入，发布版 Agent 生成草稿至正式工单的全链路未通过验收。

## 性能

控制面混合路径包含设备和工单列表、能力查询、诊断会话、边界题与同键重放。预向量检索用发布版检索 harness 和 10,000 条合成向量。同一测试库另有 14 条冻结向量和 6 条故障测试向量。20 VU 稳态预热 30 秒。表内 HTTP、传输及业务断言失败数均为 0。

| 场景 | VU | 采样时长 | 请求数 | RPS | P50 / P95 / P99 (ms) |
| --- | ---: | ---: | ---: | ---: | --- |
| 控制面稳态首跑 | 20 | 180 秒 | 495,168 | 2,750.29 | 4.57 / 23.00 / 32.15 |
| 预向量检索稳态首跑 | 20 | 180 秒 | 14,191 | 78.78 | 226.84 / 401.47 / 495.23 |
| 控制面短稳态首跑 | 5 | 143.57 秒，中止 | 187,990 | 1,309.42 | 2.24 / 12.21 / 17.86 |
| 控制面稳态复跑 | 20 | 180 秒 | 489,486 | 2,718.80 | 4.54 / 23.48 / 32.84 |
| 预向量检索稳态复跑 | 20 | 180 秒 | 13,927 | 77.30 | 268.91 / 408.53 / 504.27 |
| 控制面短稳态复跑 | 5 | 900 秒 | 1,167,192 | 1,296.84 | 2.23 / 12.43 / 18.21 |

首轮因宿主同步活动中止短稳态。复跑先把采样写入本机非同步目录，期间仍观察到宿主后台活动。数值按本机固定配置报告。

## 未通过项和复测范围

| 检查 | 实测结果、源码根因与复查入口 |
| --- | --- |
| Voron 冻结包导入 | 随版 `load-voron-fixture` 拒绝当前冻结包的审批时间与外发标志。源码定位：`cmd/load-voron-fixture/main.go` 第 116、195 行硬编码 `!AllowExternalProcessing` 且要求精确匹配旧包 `ReviewedAt`，与 12 月 1 日更新后的 `data/source-registry/voron-v24-configuration.json` 冲突。隔离导入核验原件和固定引用的切块哈希后补齐 14 个切块和 14 条向量。 |
| 支持题的引用绑定 | 登记 Voron V2.4，询问「Voron V2.4 的 Klipper 配置文件应如何组织？」。在真实 API 和 Pi Fixture 下，桌面和窄屏均得到 `evidence_binding_failed` 并转人工，预期至少一条引用，实得零条。源码定位：`voron-v24-klipper-configuration-organization` 采用 `strict_chunk` 单切块绑定（`e25549cc-...`），而 `services/agent-runtime/src/fixture-server.ts` 请求 `top_k: 2` 并全量引用返回切块（且无在线向量时中文问题对英文文档的 `'simple'` 分词回退到前序切块），触发 `internal/application/diagnosis.go` `validateEvidencePolicy` 整轮拒绝。 |
| 停压连接恢复 | 单独重启同一栈，跑 20 VU、60 秒控制面混合路径，197,904 个请求全部通过。停压满 300 秒，API TCP 为 21（压前 9），PostgreSQL 为 24（压前 12），全部数据库会话为 `idle`，River 非终态任务及空闲事务为零。源码定位：`internal/adapters/postgres/store.go` 未显式设置 `pgxpool` `MaxConnIdleTime`（默认 30 分钟 > 300 秒观测窗），属连接池正常空闲保留而非泄漏。 |

复查使用 `make -k check`、`make -k web-quality`、`make release-scan` 与真实 API 的 Playwright 用例。k6 使用 `scripts/k6/scenario1b-controlplane.js` 和 `scenario1a-search.js`。本轮归档保存了命令、失败日志、浏览器截图、k6 原始采样、连接时间序列和 SHA-256 清单。测试栈与检索 harness 已停止，测试卷保留。
