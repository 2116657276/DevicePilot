# Web 前端（R6.1/R6.2/R7.4/R8.1/R8.2）

这是 DeviceCopilot 的最小前端闭环，使用 React、Vite、Ant Design 和 TanStack Query。开发服务器固定监听 `127.0.0.1:18100`，通过 Vite `/api` 代理访问 Go API `127.0.0.1:18080`；不会直接连接 PostgreSQL、MinIO 或 MCP。

## 本地运行

```text
npm ci
npm run dev
```

浏览器打开 `http://127.0.0.1:18100`。API 地址可通过 `VITE_API_BASE_URL` 覆盖，默认值为 `/api`。前端会话令牌只保存在内存，刷新页面后需要重新登录。

## 检查

```text
npm run generate:api
npm run lint
npm run typecheck
npm test
npm run build
npm run quality:bundle
npm run quality:lighthouse
npm run test:e2e
npm run test:visual
```

`src/api/generated.ts` 由根目录 `api/openapi.yaml` 生成，不手工修改。固定浏览器测试使用 mock API，不依赖 DeepSeek、BGE-M3、PostgreSQL 或 MinIO。

根目录的 `make web-quality` 依次执行 lint、类型检查、单元测试、生产构建、首屏构建预算、三次移动端 Lighthouse、Mock E2E 和视觉回归。Lint 使用 ESLint flat config、TypeScript、React Hooks 与 JSX 无障碍规则，任何 warning 都会失败。首屏预算只计算 Vite manifest 中未登录入口的静态依赖：JavaScript 不超过 240 KiB gzip，CSS 不超过 16 KiB gzip；已登录的应用壳层和角色页面保持按需加载。Lighthouse 要求登录页移动端性能至少 80、无障碍至少 95，并保留 Best Practices 检查。

视觉基线固定使用 Playwright Chromium、UTC、`zh-CN`、确定性 Mock、固定视口和禁用动画。提交的快照只包含脱敏 Mock 数据；CI 在 Linux Chromium 上运行，失败时会上传 trace、差异图、实际截图和 Lighthouse 报告。

当前闭环覆盖注册/登录、集中管理的 R7 固定演示型号 catalog（含 Creality、Elegoo 等明确标注覆盖边界的切片）、设备登记、诊断结果、受控文本附件、引用、风险、不确定性、转人工、工单草稿确认、工单状态操作、事件查看和管理员异步任务状态。演示 catalog 不等同于 R10 reviewed 评测的全部 active 型号。R8.1 在工单详情中增加了客户评论、协作人员分派、内部备注和维修结果表单；R8.2 使用带 Bearer 的工单 SSE，按 `Last-Event-ID` 接收增量事件，连接结束或失败后使用 `afterSequence` 轮询并按序列去重。前端只调用 Go OpenAPI，不保存内部备注或一次性确认令牌到持久化缓存；查询失败提供重试，受保护请求收到 401 会清理内存会话，429 会显示重试等待。图片分析、附件自动外发和 WebSocket 仍不在当前范围。

引用中的 `knowledgeLayer` 会显示为具体型号、型号族、固件生态或通用维修层级。前端不自行判断引用是否适用，型号解析、品牌隔离和 citation 校验仍由 Go 控制面负责；Prusa pending 资料不会进入当前演示。

## 真实本机 Fixture 演示

根目录 `make demo` 会启动 Go `18080`、Python `18090` 和本前端 `18100`，并只在此前端进程启用 `VITE_DEMO_MODE=true`。登录后的页面会明确标记“本机 Fixture 演示”：Python 使用仅本机启用的固定 fixture，通过 Go 只读 MCP 获取真实引用，不调用 DeepSeek。另一个终端运行 `make demo-eval`，它以 `eval/demo/fixture-demo-v1.json` 的当前 R10 受控三场景验证引用和两类人工接管，不生成虚构工单；历史 R6.2 Fixture 仍保留在 `eval/demo/r6-2-demo-v1.json`。

`make web-e2e-real` 必须在 `make demo` 已就绪时运行；它不启动服务、不拦截 API、不读写数据库，而是使用带时间戳的 `local-e2e` 账号完成当前页面中的注册、设备登记、当前已发布 Voron V2.4/Klipper 能力的正常引用结果、未覆盖故障的转人工和高风险安全接管。缺少前端、Go、MinIO 或 Pi Fixture 服务时，它会明确指出未满足的前置条件。历史 `eval/demo/r6-2-demo-v1.json` 继续保留为 R6.2 追溯数据，但浏览器 E2E 不能绕过现行 R10 capability gate。R7 多型号页面展示不等同于 R10 reviewed 评测的全部 active 型号；`make web-e2e-mock` 继续作为快速 UI 回归。演示报告只保存问题哈希、引用/版本 ID、结果哈希和状态，不保存令牌或完整正文。
