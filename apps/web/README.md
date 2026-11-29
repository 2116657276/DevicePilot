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
npm run typecheck
npm test
npm run build
npm run test:e2e
```

`src/api/generated.ts` 由根目录 `api/openapi.yaml` 生成，不手工修改。固定浏览器测试使用 mock API，不依赖 DeepSeek、BGE-M3、PostgreSQL 或 MinIO。

当前闭环覆盖注册/登录、集中管理的 R7 固定演示型号 catalog（含 Creality、Elegoo 等明确标注覆盖边界的切片）、设备登记、诊断结果、引用、风险、不确定性、转人工、工单草稿确认、工单状态操作和事件查看。演示 catalog 不等同于 R10 reviewed 评测的全部 active 型号。R8.1 在工单详情中增加了客户评论、协作人员分派、内部备注和维修结果表单；R8.2 使用带 Bearer 的工单 SSE，按 `Last-Event-ID` 接收增量事件，连接结束或失败后使用 `afterSequence` 轮询并按序列去重。前端只调用 Go OpenAPI，不保存内部备注或一次性确认令牌到持久化缓存；查询失败提供重试，受保护请求收到 401 会清理内存会话，429 会显示重试等待。工单 WebSocket、附件和图片分析仍属于后续阶段。

引用中的 `knowledgeLayer` 会显示为具体型号、型号族、固件生态或通用维修层级。前端不自行判断引用是否适用，型号解析、品牌隔离和 citation 校验仍由 Go 控制面负责；Prusa pending 资料不会进入当前演示。

## R6.2 真实本机演示

根目录 `make demo` 会启动 Go `18080`、Python `18090` 和本前端 `18100`。Python 使用仅本机启用的固定 fixture；fixture 通过 Go 只读 MCP 获取真实引用，不调用 DeepSeek。另一个终端运行 `make demo-eval`，验证三条固定场景、Go 工单确认、重复确认幂等和事件列表。R7 多型号前端演示由页面中的型号选择器和边界选项完成；`make web-e2e-mock` 继续运行带请求夹具的快速 UI 回归，`make web-e2e-real` 在本机服务已启动时运行不拦截 API 的注册/设备流程。演示报告只保存问题哈希、引用/版本 ID、结果哈希和状态，不保存令牌或完整正文。
