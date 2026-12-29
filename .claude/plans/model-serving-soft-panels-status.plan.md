# Plan: 模型状态图表（柔和面板）

**Source PRD**: `.claude/prds/model-serving-soft-panels.prd.md`
**Selected Milestone**: 3. 模型状态图表
**Complexity**: Medium
**Mockup**: https://claude.ai/artifact/GRjCw1EzmgCZ29yvE4QTNk （A 柔和面板 · 工作台，“模型运行状态”）

## Summary

工作台的推理服务表格换成状态卡片，每个推理服务一张：状态、当前吞吐和走势、KV Cache 占用、首 Token 延迟、运行 / 排队，有问题的排在前面。走势来自现有的 Prometheus 范围查询接口，不改后端。

## Decisions

- **历史吞吐可以直接取得**（回答 PRD 的未决问题）：当前吞吐用的指标带有 `namespace` 和 `inference_service` 标签，用现有的 `/prometheus/query_range` 按服务汇总，一次返回全部服务。每次刷新固定增加 2 个请求，与服务数量无关。能看多久取决于 Prometheus 保留了多久的数据。
- **服务很多时**（回答 PRD 的未决问题）：先显示 10 张（1440 宽时两行），其余用“查看全部 N 个”在原处展开，做法与问题区相同。
- **排序**：沿用现在的规则：未就绪、需关注、正常、已停止；同一状态内保持原顺序。不按吞吐排，否则每次自动刷新卡片都会换位置。
- **大数字与走势口径**：大数字是最近 5 分钟的速率，与现在的表格相同；走势跟随页面右上角的时间范围，速率窗口取步长和 5 分钟中较大者，避免 7 天视图漏掉两点之间的流量。
- **走势用小型 SVG**，不加依赖，不带坐标轴和提示框；纵轴从 0 开始，每张卡片用各自的最大值，因此只表示自身变化，卡片之间比较看大数字。没有数据的时段断开，不连成直线。
- **表格里的信息不减少**：引擎、模型、每个角色的副本数、GPU 规格、是否已发布都保留在卡片上。
- **颜色**：走势和 KV Cache 条用钢蓝；只有达到现有告警阈值的数字和条才用琥珀色。阈值不变。
- **没有指标时**：数字显示“-”，走势处写“暂无走势”，状态和副本照常显示。未就绪的服务在走势处写“{ready}/{replicas} 副本就绪”。
- 卡片直接放在底色上，标题在卡片上方，不再套一层白色面板。
- 服务列表页面仍是表格，不在本次范围。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Naming | `ui/src/components/model-serving/workbench-gpu-nodes.tsx` | `workbench-*.tsx`，具名导出，开头注释说明用途 |
| Status | `ui/src/components/model-serving/service-health.ts` `serviceStatus`、`healthIssues`、`SERVICE_STATUS_ORDER` | 状态、阈值和排序只有这一处定义 |
| Data access | `service-health.ts` `useServiceHealth` | 一个 React Query 包住多个查询，按 `serviceKey` 归组并相加，切换时间时保留上次结果 |
| Range query | `ui/src/lib/api/prometheus.ts` `queryPrometheusRange` | 传入 `start`、`end`、`step`、`signal` |
| Expand | `ui/src/components/model-serving/workbench-attention.tsx` | 固定数量加“查看全部 N 项 / 收起” |
| Errors | `ui/src/pages/model-serving/workbench-page.tsx` | `translateError`；指标失败由问题区的 `failedSources` 说明 |
| Logging | — | 相关代码没有日志，不添加 |
| Tests | `ui/src/components/model-serving/workbench-gpu-nodes.test.tsx` | Vitest + Testing Library，模拟翻译 |

## Files to Change

| File | Action | Why |
|---|---|---|
| `ui/src/components/model-serving/service-health.ts` | UPDATE | 吞吐查询改为可指定窗口；新增 `useServiceThroughput` |
| `ui/src/components/model-serving/service-health.test.tsx` | CREATE | 按服务归组、输入输出相加、缺一项时仍有结果、窗口选择 |
| `ui/src/components/model-serving/throughput-sparkline.tsx` 及测试 | CREATE | 小走势图：断点、单点、全 0、无数据 |
| `ui/src/components/model-serving/workbench-service-cards.tsx` 及测试 | CREATE | 状态卡片、排序、展开 |
| `ui/src/components/model-serving/workbench-services-table.tsx` | DELETE | 只有工作台使用，由卡片取代 |
| `ui/src/pages/model-serving/workbench-page.tsx` 及测试 | UPDATE | 换成卡片，走势查询失败时计入问题区 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案，删除不再使用的文案 |
| `DESIGN.md` | UPDATE | 增加状态卡片规则，去掉“表格暂时保留行线”的例外 |

不改：后端、部署行为、问题判断规则、服务列表和服务详情页面。

## Tasks

### Task 0: 新建分支
- **Action**: 从 `main` 新建 `feat/model-status-cards`，带入计划和 PRD 的改动。
- **Validate**: `git branch --show-current`

### Task 1: 每个服务的吞吐走势数据
- **Action**: 先写失败的测试，再增加 `useServiceThroughput(start, end, step)`，返回按 `serviceKey` 归组的 `[秒, tok/s]`。输入和输出分两次查询后按时间相加：同一 Pod 的两个指标去掉指标名后标签相同，不能在 PromQL 里用 `or` 合并；直接相加则会丢掉只有其中一项的服务。
- **Mirror**: `useServiceHealth`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-health.test.tsx`

### Task 2: 小走势图
- **Action**: 先写测试，再画面积加折线；相邻两点间隔明显大于步长时断开。`role="img"`，文字说明包含服务名、当前值和最大值。
- **Mirror**: `gpu-cells.tsx` 的文字说明方式
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/throughput-sparkline.test.tsx`

### Task 3: 状态卡片
- **Action**: 先写测试，再实现。卡片从上到下：状态和引擎、名称和模型、吞吐大数字、走势、KV Cache 条、首 Token、运行 / 排队、副本 / GPU / 发布状态。名称是链接，点击区域覆盖整张卡片。
- **Mirror**: `workbench-services-table.tsx` 的取值和空值处理、`ServiceStatusBadge`、`formatGPUSpec`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/workbench-service-cards.test.tsx`

### Task 4: 接入页面、文案和设计规范
- **Action**: 替换表格并删除旧文件，清理无用文案，更新 `DESIGN.md`。
- **Validate**: `pnpm --dir ui exec vitest run src/pages/model-serving src/components/model-serving`；对比两个语言文件的键；`pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json`

### Task 5: 在浏览器检查
- **Action**: 用示例数据查看：1、5、12 个服务，PD 分离，未就绪，已停止，没有监控；1440 宽和较窄窗口、浅色和深色、中文和英文、键盘操作、1 小时到 7 天。不向集群写入任何内容。
- **Validate**: 截图对照风格图；控制台没有新增错误；对比改动前后的请求数，每次刷新只多 2 个

### Task 6: 完整检查、审查和验收
- **Action**: 运行下方全部检查，做一次代码审查并修复重要问题。请产品负责人在真实页面上验收，之后才提交、合并并把阶段 3 标为 complete。
- **Validate**: 见 Validation

## Validation

```bash
pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json
make lint
make frontend
make test
graphify update .
```

## Risks

| Risk | Likelihood | Mitigation |
|---|---|---|
| 真实集群的历史数据少或为空 | Medium | 显示“暂无走势”，其他数字照常；验收时用真实集群确认 |
| 卡片比表格更占地方，难以逐列比较 | Medium | 先显示 10 张；需要逐列比较时去服务列表 |
| 各卡片纵轴不同，被误认为可以互相比高低 | Medium | 大数字放在走势上方；文字说明写明最大值 |
| 7 天范围的查询较慢 | Low | 最多 168 个点，每次刷新固定 2 个请求；加载时保留上次结果 |
| 没有监控权限的用户看不到指标 | Medium | 与现在的表格相同：显示“-”，问题区说明指标加载失败 |

## Acceptance

- [ ] 每个推理服务都有状态、吞吐走势和 KV Cache 占用，有问题的排在前面
- [ ] 原表格的每一项信息都还能找到，点击仍进入服务详情
- [ ] 工作台不再有分隔横线和面板边框
- [ ] 超过 10 个服务时可以展开和收起
- [ ] 没有监控数据时，状态和副本照常显示
- [ ] 浅色、深色、中文、英文、键盘操作和较窄窗口均可用
- [ ] 全部检查通过
- [ ] 产品负责人在真实页面上验收
