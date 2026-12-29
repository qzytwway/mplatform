# Plan: 创建推理服务页面的提示与报错

**Source**: 2026-12-29 设计评审（28/40，目标 30/40；`.claude/prds/model-serving-soft-panels.prd.md` 的 Success Metrics）
**Complexity**: Medium

## Summary

让创建页面说真话、说清楚：GPU 是否够用不再暗示显存也够；填错的字段在原处说明；GPU 不够时告诉用户怎么改；选择引起的其他改动要说出来。只改前端，提交给后端的内容不变。

## Decisions

- **GPU 结论**：绿勾文字改为“空闲 GPU 够用（未检查显存）”。估算模型显存需要模型大小数据，不在本次范围。申请 0 张时用琥珀色写“没有申请 GPU，多数模型无法启动”，仍允许提交，因为后端允许。
- **放不下时**：写出单台最多空闲几张、每个 Pod 需要几张，并建议减少每 Pod GPU 数。“一直 Pending”改为“一直排队，无法启动”。
- **字段报错**：沿用浏览器自带的校验规则，但不显示浏览器气泡；所有受检查的字段都在下方用页面语言说明原因、标红并设置 `aria-invalid`，光标移到第一个出错的字段。名称字段的现有做法推广到其他字段。
- **CPU 和内存**：增加格式检查。规则与 Kubernetes 数量格式一致，不能比后端更严，否则会挡住原本能提交的值。
- **服务器拒绝时**：信息留在提交按钮旁，不再只有几秒的弹窗；在预览窗口点“确认创建”失败时，显示在窗口内。服务器原文保留，前面加一句中文说明。不改后端，因此不能自动定位到字段；上一条会先拦住常见的格式错误。
- **自动改动的提示**：比较改动前后的值，只在用户的设置真的被改掉时提示：部署方式改回单机、路由改回默认、解析器被清空、PD 每副本节点数改回 1、指定节点被清空。提示显示在所点选项的下方，下一次选择时更新。
- **命名空间**：`common.fields.namespace` 的中文改为“命名空间”。这是公用文案，其他用到它的页面会一起改变。
- **推理引擎**：选择框下显示所选引擎的一句话说明。写文案前先查 vLLM 和 SGLang 官方文档。
- 编辑页面共用这个表单，会得到同样的报错方式。

不做：复制已有服务、显存估算、离开前确认、后端返回字段名。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Field errors | `ui/src/components/model-serving/service-config-form.tsx:270-306` | `onInvalid` 记录原因，`aria-invalid` 加 `aria-describedby`，修改后清除 |
| Folded fields | `ui/src/components/model-serving/service-more-settings.tsx` `onInvalidCapture` | 折叠区内有字段出错时先展开 |
| Fit estimate | `ui/src/components/model-serving/service-gpu-plan.ts` `gpuFit` | 纯函数，返回数字，文字由组件决定 |
| Automatic changes | `ui/src/components/model-serving/service-form-changes.ts` | 纯函数，配套 `.test.ts` |
| Logging | — | 相关代码没有日志，不添加 |
| Tests | `ui/src/components/model-serving/service-config-form.test.tsx:158` | Vitest + Testing Library，模拟浏览器校验 |

## Files to Change

| File | Action | Why |
|---|---|---|
| `ui/src/components/model-serving/service-gpu-plan.ts` 及测试 | UPDATE | 增加单台最多空闲数 |
| `ui/src/components/model-serving/service-gpu-summary.tsx` 及测试 | UPDATE | 新的 GPU 结论文字，侧边栏和预览共用 |
| `ui/src/components/model-serving/field-error.tsx` 及测试 | CREATE | 字段下方的错误说明，以及从浏览器校验结果得出原因 |
| `ui/src/components/model-serving/service-config-form.tsx` 及测试 | UPDATE | 统一收集错误、服务器错误、自动改动提示、引擎说明 |
| `service-mode-fields.tsx`、`service-more-settings.tsx`、`service-engine-fields.tsx` | UPDATE | 各字段接上错误说明 |
| `ui/src/components/model-serving/service-preview-dialog.tsx` | UPDATE | 在窗口内显示创建失败的原因 |
| `ui/src/components/model-serving/service-form-changes.ts` 及测试 | UPDATE | 得出哪些设置被自动改掉 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案，同步删除不再使用的文案 |

## Tasks

### Task 0: 新建分支
- **Action**: 从 `main` 新建 `feat/service-create-feedback`，带入本计划。
- **Validate**: `git branch --show-current`

### Task 1: GPU 结论
- **Action**: 先写测试：够用、0 张、没有空闲、单台放不下、只放得下一部分、vGPU；再改计算和文字。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-gpu-plan.test.ts src/components/model-serving/service-gpu-summary.test.tsx src/components/model-serving/service-launch-panel.test.tsx`

### Task 2: 字段报错
- **Action**: 先写测试：必填、太长、格式、数值过小或过大、折叠区内字段；CPU 和内存用后端也接受的写法（`8`、`500m`、`32Gi`、`1.5`、`1e3`）确认不会被误拦。再实现并接到所有受检查的字段。
- **Mirror**: `service-config-form.tsx:270-306`
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/field-error.test.tsx src/components/model-serving/service-config-form.test.tsx`

### Task 3: 服务器错误
- **Action**: 先写测试：预览失败、确认创建失败、编辑保存失败，信息都留在按钮旁或窗口内，再次提交时清除。
- **Validate**: 同上

### Task 4: 自动改动提示
- **Action**: 先写纯函数测试：每种改动各一条，没有实际改动时不提示；再显示在所点选项下方，用 `aria-live` 播报。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-form-changes.test.ts src/components/model-serving/service-config-form.test.tsx`

### Task 5: 命名空间和引擎说明
- **Action**: 查官方文档后写引擎说明；改中文文案；对比两个语言文件的键。
- **Validate**: `pnpm --dir ui exec tsc --noEmit -p tsconfig.app.json`

### Task 6: 浏览器检查、完整检查、重新打分
- **Action**: 用示例数据重走评审时的 12 个画面，另看编辑页面和窄窗口；不向集群写入任何内容。运行下方检查后，请独立评审按同样 10 项标准打分，如实报告结果。之后请产品负责人验收，再提交和合并。
- **Validate**: 见 Validation；浏览器控制台没有新增错误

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
| CPU、内存检查比后端更严，挡住原本能用的值 | Medium | 按 Kubernetes 数量格式写，并测试少见写法 |
| 关掉浏览器气泡后，出错时没有任何提示 | Medium | 每个受检查的字段都测试；漏接的字段仍显示浏览器气泡 |
| 提示太多，页面变乱 | Low | 只在用户的设置真的被改掉时提示 |
| 改公用文案影响其他页面 | Low | 只改一个词，逐页核对使用处 |
| 重新打分仍不到 30 | Medium | 如实报告；“复制为新服务”是下一个候选 |

## Acceptance

- [x] GPU 够用时说明没有检查显存；申请 0 张时有警告
- [x] GPU 不够时写明单台最多空闲几张和怎么改
- [x] 每个受检查的字段出错时，都在原处用页面语言说明
- [x] 服务器拒绝的原因留在页面上，不会自动消失
- [x] 选择引起的其他改动有提示
- [x] 提交给后端的内容不变
- [x] 全部检查通过，并完成重新打分（28/40，未达到 30 的目标）
- [x] 产品负责人在真实页面上验收
