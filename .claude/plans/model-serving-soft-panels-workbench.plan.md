# Plan: 工作台总览图表（柔和面板）

**Source PRD**: `.claude/prds/model-serving-soft-panels.prd.md`
**Selected Milestone**: 2. 工作台总览图表
**Complexity**: Medium
**Mockup**: https://claude.ai/artifact/GRjCw1EzmgCZ29yvE4QTNk （A 柔和面板 · 工作台）

## Summary

工作台换成柔和面板，从上到下依次是：需要关注的问题、用量走势和 GPU 占用两块图表、推理服务、模型排行和调用方限流。原来的“问题优先 / 概览”两种布局合并为一种。用量图要把输入和输出分开画，现有接口只给每个调用方的合计，因此后端用量走势接口增加两组合计数据，原有字段不变。

## Decisions

- **合并两种布局**（回答 PRD 的未决问题）：问题固定在最上面，图表直接展示，不再需要切换，也不再把用量折叠起来。浏览器里保存的旧布局选择不再读取。
- **问题区**：显示总数和前 6 项，严重的在前；超过 6 项时用“查看全部 N 项”在原处展开。没有问题时仍是一行“没有需要关注的问题”。严重和警告除颜色外还用不同图标区分。
- **用量面板**：Token 总量用大字，旁边是请求数（附平均耗时）和 P95 首 Token 延迟，下面是输入、输出两条面积走势，时间范围跟随页面右上角。
- **每个调用方的走势线不再放在工作台**，仍在“用量”页面；工作台保留调用方限流。
- **GPU 面板**：圆环显示已分配比例，下面每个节点一排格子，未就绪的节点在前并标明。空闲数中位于未就绪节点上的部分单独写明不可用。整卡与 vGPU 沿用现在的分开计算；单节点超过 16 张时改用进度条。节点很多时面板内滚动。
- 分配量不是健康状态，格子和圆环只用钢蓝色；未就绪节点才用红色。
- **推理服务表格原样放进面板**，本阶段只去掉外框横线。表格行之间的细线保留到阶段 3，届时整张表换成模型状态图表。
- 原来五个数字都保留：就绪数移到推理服务面板标题旁，GPU 数移到 GPU 面板，其余在用量面板。
- 输入与输出由后端在同一次查询里汇总，不增加 Prometheus 查询次数，也不在前端重复写网关指标名和调用方过滤规则。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Naming | `ui/src/components/model-serving/workbench-gpu-nodes.tsx:17` | `workbench-*.tsx`，具名导出，开头注释说明用途 |
| Panel | `ui/src/components/model-serving/soft-panel.tsx:6` | `SoftPanel` 无边框；页面根元素带 `data-soft-ground` |
| GPU cells | `ui/src/components/model-serving/service-launch-panel.tsx:152` | 按数量画格子，超过 16 张改用一条，`role="img"` 加完整文字说明 |
| Chart | `ui/src/components/observability/time-series-chart.tsx:36` | `ChartContainer` + recharts，关闭动画，数字用等宽字体 |
| Errors (UI) | `ui/src/pages/model-serving/workbench-page.tsx:281` | 加载占位、`translateError`、未配置 Prometheus 三种情况分开 |
| Errors (Go) | `pkg/modelserving/usage.go:165` | Prometheus 查询失败返回 502 和错误信息 |
| Data access | `ui/src/lib/api/model-usage.ts:43` | React Query hook，切换时间时保留上一次结果 |
| Logging | — | 相关代码没有日志，不添加 |
| Tests (UI) | `ui/src/components/model-serving/usage-trend.test.tsx:23` | Vitest + Testing Library，模拟图表和翻译 |
| Tests (Go) | `pkg/ai/tool_inference_metrics_test.go:30` | 用 `httptest` 假 Prometheus；用量接口目前没有测试 |

## Files to Change

| File | Action | Why |
|---|---|---|
| `pkg/modelserving/usage.go` | UPDATE | 走势接口增加 `input`、`output` 两组全部调用方合计 |
| `pkg/modelserving/usage_test.go` | CREATE | 覆盖合计、原有 `series` 不变、只有输入没有输出、查询失败 |
| `ui/src/lib/api/model-usage.ts` | UPDATE | 增加对应类型 |
| `ui/src/components/model-serving/soft-panel.tsx` | UPDATE | 标题行可带说明和链接；创建页面用法不变 |
| `ui/src/components/model-serving/gpu-cells.tsx` | CREATE | 从 `service-launch-panel.tsx` 抽出格子 / 进度条，两处共用 |
| `ui/src/components/model-serving/service-launch-panel.tsx` | UPDATE | 改用 `gpu-cells.tsx`，外观不变 |
| `ui/src/components/model-serving/workbench-usage-panel.tsx` | CREATE | 用量数字和输入 / 输出走势图 |
| `ui/src/components/model-serving/workbench-usage-panel.test.tsx` | CREATE | 有数据、无数据、失败、未配置监控 |
| `ui/src/components/model-serving/workbench-gpu-nodes.tsx` | UPDATE | 圆环加节点格子图 |
| `ui/src/components/model-serving/workbench-gpu-nodes.test.tsx` | CREATE | 未就绪在前、不可用空闲数、整卡 / vGPU、超过 16 张、无节点 |
| `ui/src/components/model-serving/workbench-attention.tsx` | UPDATE | 单一样式、最多 6 项、可展开；去掉 `grouped` 和边框 |
| `ui/src/components/model-serving/workbench-attention.test.tsx` | CREATE | 顺序、展开、无问题、加载中 |
| `ui/src/components/model-serving/workbench-attention-items.ts` 及测试 | UPDATE | 若新样式不再显示 `action`，一并移除该字段 |
| `ui/src/components/model-serving/workbench-services-table.tsx` | UPDATE | 固定显示状态列，移除不再使用的 `statusColumn` 开关 |
| `ui/src/components/observability/observability-unavailable.tsx` | UPDATE | 允许在面板内去掉虚线框；其他页面不变 |
| `ui/src/pages/model-serving/workbench-page.tsx` | UPDATE | 新布局，删除布局切换、`StatStrip` 和折叠区 |
| `ui/src/pages/model-serving/workbench-page.test.tsx` | CREATE | 问题在最上面；一个数据源失败时其他面板照常显示 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案，同步删除不再使用的文案 |
| `DESIGN.md` | UPDATE | 工作台归入柔和面板，更新问题区、数字条、GPU 行的说明 |

不改：`ui/src/components/ui/` 公共组件、共用的 `Section`、用量页面、问题的判断规则、集群或部署行为。

## Tasks

### Task 0: 新建分支
- **Action**: 从 `main` 新建 `feat/workbench-soft-panels`，计划和 PRD 的改动一并带入。
- **Validate**: `git branch --show-current`

### Task 1: 用量走势接口给出输入和输出合计
- **Action**: 先写失败的测试，再返回 `input`、`output`，格式与现有 `points` 相同（`[秒, 数量]`，按时间排序）。未配置监控时返回空数组。`series` 不变。
- **Mirror**: `usage.go:138`；假 Prometheus 参照 `pkg/ai/tool_inference_metrics_test.go:30`
- **Validate**: `go test ./pkg/modelserving -run TestGetUsageSeries`

### Task 2: 面板标题和 GPU 格子
- **Action**: 扩展 `SoftPanel`；抽出 `gpu-cells.tsx`，先保证创建页面的现有测试不改也能通过。
- **Mirror**: `service-launch-panel.tsx:152`、`section.tsx:15`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-launch-panel.test.tsx src/components/model-serving/service-config-form.test.tsx`

### Task 3: 用量面板
- **Action**: 先写测试，再做数字和面积图。输入用 `--chart-1`，输出用 `--chart-4`，图例写文字和各自总量，图表带文字说明。
- **Mirror**: `time-series-chart.tsx:36`、`usage-trend.tsx:43`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/workbench-usage-panel.test.tsx`

### Task 4: GPU 面板
- **Action**: 先写测试，再做圆环和节点格子图；沿用页面里现有的整卡 / vGPU 合计规则，并移入此组件。圆环用简单 SVG，不加依赖。
- **Mirror**: `workbench-page.tsx:183`、`gpu-cells.tsx`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/workbench-gpu-nodes.test.tsx`

### Task 5: 问题区
- **Action**: 先写测试，再改成无边框色块，默认 6 项，可展开和收起。每项仍可点击进入对应页面。
- **Mirror**: `workbench-attention.tsx:47`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/workbench-attention.test.tsx src/components/model-serving/workbench-attention-items.test.ts`

### Task 6: 组装页面、文案和设计规范
- **Action**: 合并布局，启用新底色；窗口较窄时两块图表上下排列。清理本次改动造成的无用代码和文案，更新 `DESIGN.md`。
- **Mirror**: `service-create-page.tsx:35`
- **Validate**: `pnpm --dir ui exec vitest run src/pages/model-serving src/components/model-serving`；对比两个语言文件的键；`pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json`

### Task 7: 在真实页面检查
- **Action**: 用新后端查看工作台：1440 宽和较窄窗口、浅色和深色、中文和英文、键盘操作、1 小时到 7 天。若集群没有足够数据，用浏览器拦截接口返回示例数据检查图表，不向集群写入任何内容。再看一眼创建页面和用量页面没有变化。
- **Validate**: 截图对照风格图；浏览器控制台没有新增错误；与改版前对比请求数没有增加

### Task 8: 完整检查和审查
- **Action**: 运行下方全部检查，做一次代码审查并修复重要问题，然后请产品负责人验收；验收后才提交、合并并把 PRD 阶段 2 标为 complete。
- **Validate**: 见 Validation

## Validation

```bash
go test ./pkg/modelserving
pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json
make lint
make frontend
make test
graphify update .
```

## Risks

| Risk | Likelihood | Mitigation |
|---|---|---|
| 习惯“概览”布局的人找不到切换按钮 | Medium | 新页面包含两种布局的主要内容；每个调用方的走势在用量页面 |
| 没有监控数据，图表是空的 | Medium | 用量面板显示原因和设置入口，GPU、服务和问题照常显示 |
| 走势图各点相加与总量有小差别 | Medium | 两者都是 Prometheus 估算；大字和图例使用同一份总量，走势只表示变化 |
| 用户把未就绪节点的空闲 GPU 当成可用 | Medium | 单独写明其中多少张不可用 |
| 抽出 GPU 格子影响创建页面 | Low | 创建页面现有测试不改，另做截图检查 |
| 表格放进面板后仍有行线，与风格图不完全一致 | High | 已知并接受，阶段 3 替换整张表 |

## Acceptance

- [ ] 打开工作台先看到问题，再看到用量走势和 GPU 占用图，不需要切换或展开
- [ ] 除推理服务表格的行线外，没有分隔横线和面板边框
- [ ] 原来五个概要数字、模型排行、调用方限流和所有链接都还能找到
- [ ] 未配置监控或某个数据源失败时，其他面板照常可用
- [ ] 浅色、深色、中文、英文、键盘操作和较窄窗口均可用
- [ ] 创建推理服务和用量页面没有变化
- [ ] 全部检查通过
- [ ] 产品负责人在真实页面上验收
