# Plan: 创建推理服务改版（柔和面板）

**Source PRD**: `.claude/prds/model-serving-soft-panels.prd.md`
**Selected Milestone**: 1. 创建推理服务改版
**Complexity**: Medium
**Mockup**: https://claude.ai/artifact/GRjCw1EzmgCZ29yvE4QTNk （A 柔和面板 · 创建推理服务）

## Summary

把创建推理服务的长表单改成三块白色面板（模型、部署方式、资源）加一块收起的“更多设置”，右侧固定一块深色面板，显示预计占用的 GPU 和创建按钮。只改界面：表单的值、提交内容、后端接口都不变。编辑页面共用同一表单，一起换新样式。

## Decisions

- **所有现有字段都保留**，字段的 `id` 不变。命名空间、镜像、路由、网络说明、引擎参数、额外参数、环境变量、调度移入“更多设置”。
- “更多设置”在标题行写明包含什么，并显示当前命名空间；编辑时、或其中已有非默认值时自动展开。
- 收起时内容仍保留在页面里（`forceMount` + `hidden`）。其中有字段不合法时先自动展开，再由浏览器定位，否则提交会没有反应。
- 模型、引擎、部署方式、GPU 类型改用原生单选按钮做成的卡片 / 分段按钮，键盘可用，不加新依赖。不能选的部署方式直接写出原因。
- 模型很多时，模型卡片区域限高滚动，不另做一套下拉框。
- GPU 图沿用 `gpuFit` 的估算方法，并写明“预计位置，实际由集群安排”。它仍只提醒，不阻止创建。
- 编辑时不显示 GPU 图（沿用现状：服务已占用自己的 GPU），右侧只显示服务概要和保存按钮。
- 页面底色只在含新面板的页面生效，其他页面不变。
- 不使用风格图里的“部署后剩余”等重复信息，避免同一数字出现多次。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Naming | `ui/src/components/model-serving/service-gpu-summary.tsx:12` | 文件名 kebab-case，组件具名导出，开头用注释说明用途 |
| Form state | `ui/src/components/model-serving/service-form-changes.ts:44` | 选项联动写成纯函数，界面只调用 |
| GPU estimate | `ui/src/components/model-serving/service-gpu-plan.ts:84` | 计算与显示分开，估算只提醒不拦截 |
| Errors | `ui/src/components/model-serving/service-config-form.tsx:171` | `toast.error(translateError(err, t))`；字段错误显示在字段下 |
| Disabled reason | `ui/src/components/model-serving/service-config-form.tsx:704` | 按钮旁写出不能创建的原因，并用 `aria-describedby` 关联 |
| Data access | `ui/src/components/model-serving/service-config-form.tsx:86` | 使用 `lib/api` 里现有的 hooks，不新增请求 |
| Logging | — | 前端没有日志约定，不添加 |
| Tests | `ui/src/components/model-serving/service-config-form.test.tsx:63` | Vitest + Testing Library，模拟接口，按标签查找元素 |

## Files to Change

| File | Action | Why |
|---|---|---|
| `ui/src/styles/theme.css` | UPDATE | 新增浅色和深色主题的页面底色变量 `--ground` |
| `ui/src/styles/base.css` | UPDATE | 登记该颜色；页面含新面板时使用它作底色 |
| `ui/src/components/model-serving/soft-panel.tsx` | CREATE | 无边框白色面板（标题 + 内容），阶段 2、3 继续使用 |
| `ui/src/components/model-serving/choice-group.tsx` | CREATE | 原生单选：卡片和分段两种外观 |
| `ui/src/components/model-serving/choice-group.test.tsx` | CREATE | 选择、禁用及原因 |
| `ui/src/components/model-serving/deployment-mode-picture.tsx` | CREATE | 三种部署方式的小示意图 |
| `ui/src/components/model-serving/service-gpu-plan.ts` | UPDATE | `gpuFit` 多返回每个节点预计放几张 |
| `ui/src/components/model-serving/service-gpu-plan.test.ts` | UPDATE | 覆盖每个节点的预计占用 |
| `ui/src/components/model-serving/service-launch-panel.tsx` | CREATE | 右侧深色面板：GPU 总数、是否放得下、节点图、概要、按钮 |
| `ui/src/components/model-serving/service-launch-panel.test.tsx` | CREATE | 占用、放不下、读取失败、vGPU、节点很多 |
| `ui/src/components/model-serving/service-mode-fields.tsx` | UPDATE | 部署方式改为卡片；副本等数量字段拆到资源面板；去掉 PD 边框 |
| `ui/src/components/model-serving/service-mode-fields.test.tsx` | UPDATE | 适配拆分后的组件 |
| `ui/src/components/model-serving/service-config-form.tsx` | UPDATE | 新布局；“更多设置”拆成单独文件，避免文件继续变大 |
| `ui/src/components/model-serving/service-more-settings.tsx` | CREATE | 收起的设置，内容来自现有表单 |
| `ui/src/components/model-serving/service-config-form.test.tsx` | UPDATE | 下拉框操作改为单选；新增收起字段的测试 |
| `ui/src/pages/model-serving/service-create-page.tsx`, `service-edit-page.tsx` | UPDATE | 启用新底色，加载占位与新布局一致 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案，两种语言同步 |
| `DESIGN.md` | UPDATE | 写入“柔和面板”规则和适用范围；其他页面仍按原规则 |

不改：后端、接口、`service-form.ts` 的提交内容、`ui/src/components/ui/` 里的公共组件。端到端测试只调用接口，不操作这个表单，因此无需修改。

## Tasks

### Task 1: 计算每个节点的预计占用
- **Action**: 先写失败的测试，再让 `gpuFit` 返回每个候选节点的已占用、可分配和本次预计数量；现有返回值不变。
- **Mirror**: `service-gpu-plan.ts:84`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-gpu-plan.test.ts`

### Task 2: 底色、面板和单选组件
- **Action**: 新增 `--ground`、`SoftPanel`、`ChoiceGroup`、部署方式示意图。选中状态不能只靠颜色，焦点必须清晰可见。
- **Mirror**: 现有主题变量、`DESIGN.md` 的钢蓝配色和状态色规则
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/choice-group.test.tsx`

### Task 3: 右侧面板
- **Action**: 显示 GPU 总数、是否放得下、每个节点的格子图、概要和按钮。节点按预计占用优先，最多显示 4 个，其余写明数量；单个节点超过 16 张（例如 vGPU）时改用进度条。
- **Mirror**: `service-gpu-summary.tsx` 的加载、失败和放不下的文案；预览弹窗继续使用原组件
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-launch-panel.test.tsx`

### Task 4: 重排表单
- **Action**: 组成三块面板和“更多设置”；窗口较窄时右侧面板移到表单下方，操作按钮保持可见。编辑模式仍锁定名称、命名空间、模型、引擎和部署方式。
- **Mirror**: `service-form-changes.ts` 的联动函数原样使用
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving`

### Task 5: 文案和设计规范
- **Action**: 中英文同步；部署方式配一句大白话说明；更新 `DESIGN.md`。
- **Validate**: 对比两个语言文件的键是否一致；`pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json`

### Task 6: 在真实页面检查
- **Action**: 启动前端，查看创建和编辑页面：单机、多机、PD、vGPU；浅色和深色；中文和英文；宽 1440 和较窄的窗口；仅用键盘操作。打开预览但不确认，不在集群里创建服务。
- **Validate**: 截图对照风格图，浏览器控制台没有新增错误

### Task 7: 完整检查和审查
- **Action**: 运行下方全部检查，再做一次代码审查并修复重要问题。
- **Validate**: 见 Validation

## Validation

```bash
pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json
pnpm --dir ui run lint
pnpm --dir ui run test
make frontend
make test
graphify update .
```

## Risks

| Risk | Likelihood | Mitigation |
|---|---|---|
| 收起的字段有错误，点创建没反应 | Medium | 出错时自动展开，并写测试覆盖 |
| 用户误以为 GPU 图是真实分配 | Medium | 标明“预计位置”，沿用“估算”说法 |
| 移动字段时漏掉或改变提交内容 | Medium | 字段 `id` 和提交逻辑不变，保留现有的提交内容测试 |
| 深色主题下右侧面板与背景分不清 | Medium | 单独检查并调整底色 |
| 浅底色输入框边界不明显 | Medium | 检查对比度，不够时保留一圈很淡的边界 |
| 阶段间风格不一致 | High | 已知并接受；阶段 2、3 继续统一 |

## Acceptance

- [ ] 创建页面没有分隔横线和面板边框，整体与风格图 A 一致
- [ ] 不展开“更多设置”就能创建单机服务
- [ ] 所有现有设置仍能填写，提交内容与改版前一致
- [ ] 提交前能看到需要多少 GPU、是否放得下、预计使用哪些节点
- [ ] 编辑页面可以正常保存
- [ ] 浅色、深色、中文、英文、键盘操作均可用
- [ ] 全部检查通过
- [ ] 产品负责人在真实页面上验收
