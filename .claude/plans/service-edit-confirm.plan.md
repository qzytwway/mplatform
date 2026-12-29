# Plan: 编辑推理服务时，保存前确认

**Source**: 2026-12-29 重新评审（28/40）的 P1：编辑运行中的服务，把每 Pod GPU 数改成放不下的数，点“保存”立即生效，没有提醒，也没有确认。
**Complexity**: Medium

## Summary

编辑推理服务时，先告诉用户改动后 GPU 放不放得下；点“保存”后弹出确认窗口，列出改了什么、会有什么影响，确认后才提交。后端只在服务详情里多返回每个 Pod 占用的 GPU 数，保存接口和规则不变。

## 现状（已核对代码）

- `service-config-form.tsx` `handleSubmit`：编辑时直接调用 `save()`；新建才有预览窗口。
- `service-launch-panel.tsx`、`service-config-form.tsx` 的 `gpuSummary`：编辑时故意不显示 GPU 结论，因为服务自己已占用 GPU，直接算会误报“不够”。
- `pkg/modelserving/lws.go` `noSurgeRollout`：先停旧副本再起新副本，一次一个（`maxSurge: 0`，`maxUnavailable: 1`）。LeaderWorkerSet 官方文档：新副本就绪后才继续下一个。所以 GPU 放不下时：
  - 只有 1 个副本：服务中断，直到改回来。
  - 多个副本：预计停在第一个放不下的副本，其余继续按旧配置服务，但容量变少。
- `applyEdit`：已停止的服务保存后仍是停止状态，不会重建 Pod，下次启动才用新配置。
- `UpdateService` 在写入任何内容之前先检查请求，被拒绝时服务不受影响。写入开始后仍可能只完成一部分，例如工作负载已更新、路由更新失败，这时提示再保存一次。

## Decisions

### GPU 够不够

- **算法**：先把本服务现有 Pod 占用的 GPU 还给所在节点，再用现有的 `gpuFit` 计算新配置放不放得下。
- **占用数由后端给出**：服务详情的每个 Pod 增加 `gpus` 和 `gpuMode`，沿用 `gpus.go` 的 `gpuPod`，与节点“已占用”的算法一致。不能用配置里的 GPU 数代替：上次改错、滚动更新卡住时，旧 Pod 实际占 2 张，配置里却写着 50 张，会误报“够用”，而这正是用户回来改正的时候。
- **只还给同类型的节点**：整卡还给整卡节点，vGPU 还给 vGPU 节点。未分配到节点的 Pod 不占用 GPU。
- **显示位置**：编辑页右侧面板与新建一样，实时显示 GPU 总数、结论和节点图；确认窗口里再显示一次。节点图的“已占用”不含本服务，编辑时图例改为“其他占用”。
- **放不下时只警告，不禁止**：这是估算，不看节点标签、容忍、CPU 和内存；管理员也可能正准备加机器。
- **读不到节点或 Pod 时**：显示“无法读取 GPU 节点”，仍可保存。
- **已停止的服务**：结论照样显示，说明下次启动时才需要这些 GPU。

### 确认窗口

- **每次编辑保存都弹出**，不只在 GPU 放不下时：任何保存都可能重建 Pod。浏览器的字段检查先通过，才会弹出。
- **内容从上到下**：
  1. 影响：
     - 运行中、只有 1 个副本：“服务会中断，直到新 Pod 就绪。”
     - 运行中、多个副本：“副本会逐个重建，期间容量变少。”
     - PD 按 Prefill 和 Decode 各自的副本数判断，任一角色只有 1 个就算会中断；保留现有的 PD 版本提醒。
     - 已停止：“服务已停止，下次启动时使用新配置。”
     - 已发布且会中断：说明调用方会受影响。
  2. GPU 放不下时的警告：只有 1 个副本时写“服务会一直中断，直到改回来”；多个副本时写“更新会停在放不下的副本，其余继续按旧配置运行”。
  3. 改动清单：每行一个设置，“原来 → 现在”。
- **改动清单怎么得到**：比较打开页面时和现在的表单值。新增纯函数，返回字段名和前后值，文字由组件决定。名称沿用表单上的文案；PD 的设置前面标明 Prefill 或 Decode。
- **多行设置**（环境变量、节点标签、容忍）：只列增加和删除的行。
- **环境变量**：确认窗口只显示变量名和“新增、删除、已修改”，不显示值。值可能敏感，而确认窗口常被截图发给别人；要看值，返回表单即可。
- **空值**写成表单里的说法，例如“不预留”“引擎默认”“任意节点”。
- **没有改动时**：仍可保存，因为路由更新失败后要靠再次保存重试。窗口写“没有修改设置，将按原配置重新提交”。
- **按钮**：“返回修改”和“确认保存”。有 GPU 警告或会中断时，确认按钮用红色。
- **保存失败**：原因留在窗口里，关闭后仍显示在按钮旁，与新建一致。
- **页面顶部**现有的说明保留。
- **离开前确认**：窗口打开时按后退仍会询问，保存成功后不问，沿用 `LeaveGuard`。

### 不做

- 编辑时的完整 YAML 预览：需要新的后端接口，改动清单已能回答“改了什么”。
- 后端强制拒绝放不下的配置。
- 伸缩页面的 GPU 检查：同样的问题也可能存在，但不在这次评审范围，可作为下一项。
- vGPU 是否必须分布在不同物理卡：评审提出但未核实，需要先查 HAMi 文档。
- 显存估算、撤销上一次保存。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Pod GPU 数 | `pkg/modelserving/gpus.go` `gpuPod` | 已结束的 Pod 不计；区分整卡和 vGPU |
| Fit estimate | `ui/src/components/model-serving/service-gpu-plan.ts` `gpuFit` | 纯函数，返回数字，文字由组件决定 |
| 前后比较 | `ui/src/components/model-serving/service-form-changes.ts` `automaticChanges` | 纯函数加测试 |
| 确认窗口 | `ui/src/components/model-serving/service-preview-dialog.tsx` | 失败原因留在窗口内；`openedBy` 归还焦点 |
| Tests | `ui/src/components/model-serving/service-config-form.test.tsx` | Vitest + Testing Library，`createMemoryRouter` |

## Files to Change

| File | Action | Why |
|---|---|---|
| `pkg/modelserving/view.go` 及测试 | UPDATE | Pod 增加 `gpus`、`gpuMode` |
| `ui/src/lib/api/model-serving.ts` | UPDATE | `InferencePod` 的新字段 |
| `ui/src/components/model-serving/service-gpu-plan.ts` 及测试 | UPDATE | 把本服务占用的 GPU 还给节点 |
| `ui/src/components/model-serving/service-launch-panel.tsx` 及测试 | UPDATE | 编辑时也显示 GPU 结论 |
| `ui/src/components/model-serving/service-edit-changes.ts` 及测试 | CREATE | 改动清单 |
| `ui/src/components/model-serving/service-edit-dialog.tsx` 及测试 | CREATE | 确认窗口 |
| `ui/src/components/model-serving/service-config-form.tsx` 及测试 | UPDATE | 编辑时先确认再保存 |
| `ui/src/pages/model-serving/service-edit-page.tsx` 及测试 | UPDATE / CREATE | 读取服务详情（Pod、是否停止、是否发布）并传给表单 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案 |

## Tasks

### Task 0: 新建分支
- **Action**: 从 `main` 新建 `feat/service-edit-confirm`，带入本计划。
- **Validate**: `git branch --show-current`

### Task 1: 后端返回每个 Pod 的 GPU 数
- **Action**: 先写测试：整卡、vGPU、不用 GPU 的路由 Pod、已结束的 Pod。再实现。
- **Validate**: `go test ./pkg/modelserving`

### Task 2: 把自己占用的 GPU 算回来
- **Action**: 先写测试：节点已满但全是自己占的，改小或不变时够用；改成 50 时不够；整卡改 vGPU 时不还错节点；滚动更新卡住时按实际占用计算；没有 Pod 时与现在相同。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-gpu-plan.test.ts`

### Task 3: 编辑页显示 GPU 结论
- **Action**: 先写测试：编辑时显示总数和结论；读取失败时显示无法读取；已停止时说明下次启动才需要。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-launch-panel.test.tsx src/pages/model-serving`

### Task 4: 改动清单
- **Action**: 先写测试：普通设置、多行设置、环境变量不带值、PD 两个角色、vGPU 单位、空值；改了又改回去时为空。另写一个测试：表单里每个能编辑的设置被改动时，清单都不为空，防止以后新增设置时漏掉。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-edit-changes.test.ts`

### Task 5: 确认窗口并接入保存
- **Action**: 先写测试：点“保存”只弹窗、不提交；确认后才提交，且提交内容与现在相同；“返回修改”内容还在、焦点回到“保存”；保存失败时原因留在窗口；单副本、多副本、PD、已停止、已发布的说明各不相同；GPU 放不下时有警告但仍能保存；成功后不弹离开确认；新建流程不变。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-edit-dialog.test.tsx src/components/model-serving/service-config-form.test.tsx`

### Task 6: 浏览器检查、完整检查、重新打分
- **Action**: 用示例数据检查单机、PD、vGPU、已停止、已发布的服务，以及 GPU 改成 50、更新卡住后再改回来、1100px 窄窗口。不向真实集群写入任何内容。运行下方检查后，请独立评审按同样 10 项标准打分，不告知以前的分数和目标，如实报告结果。再请产品负责人验收，之后提交和合并。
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
| 明明够用却警告不够，用户以后不再理会 | Medium | 按实际 Pod 占用算回；测试节点全被自己占满的情况 |
| 总数放得下，但逐个替换的中途放不下 | Low | 估算只看最终状态，文案不承诺一定成功 |
| 改动清单漏掉某个设置，用户误以为没改 | Medium | Task 4 的全设置测试 |
| 每次保存多一步，觉得麻烦 | Medium | 窗口只写影响和改动，不放 YAML |
| 页面打开后，别人伸缩了服务 | Low | 副本数以详情接口的最新数据为准；后端保存时也保留当前副本数 |
| PD 更新卡住时的实际表现与文案不同 | Medium | DisaggregatedSet 的更新顺序尚未核实；实现前查文档，查不到就写得笼统些 |

## Acceptance

- [x] 编辑时能看到 GPU 是否放得下，且不会把自己占用的 GPU 算成不够
- [x] 点“保存”先看到改了什么、有什么影响，确认后才提交
- [x] 放不下时有明确警告，但不禁止保存
- [x] 环境变量的值不出现在确认窗口里
- [x] 提交给后端的内容和新建流程不变
- [x] 全部检查通过，并完成重新打分（29/40，之后按评审意见修正了确认窗口的说明，未再打分）
- [x] 产品负责人在真实页面上验收
