# Plan: 复制为新服务、离开前确认

**Source**: 2026-12-29 重新评审（28/40，目标 30/40）。扣分最多的两项各 2 分：操作效率（没有复制、预设或搜索）、用户控制（点“取消”直接丢掉已填内容）。
**Complexity**: Medium

## Summary

两件事：从已有的推理服务复制出一份填好的创建表单，改个名字就能创建；填过内容后要离开创建或编辑页面时，先问一句。只改前端：复制用编辑页面已有的“读取原配置”接口，创建仍走现有的预览和确认。

## Decisions

### 复制为新服务

- **入口**：服务详情页的“复制为新服务”按钮（在“修改”旁），以及服务列表每行的操作菜单。不改工作台。
- **地址**：打开 `/model-serving/services/create?cluster=…&namespace=…&from=…`。刷新页面后仍是同一份副本。带上集群名，是为了填写途中切换集群时，表单不会因为重新读取而被清空。
- **带过来的内容**：除名称外的全部设置，与编辑页面读到的相同：模型、引擎、镜像、模式、GPU、副本数、节点、参数、环境变量、调度、路由。已停止的服务带的是停止前的副本数。
- **名称留空**，不自动起名：“原名-数字”会与原服务冲突，PD 名称又最多 30 个字符，自动名称容易出错。
- **网络设置不带**：RDMA 和 KV 传输方式按当前集群重新决定，与新建一致。`formValuesFromRequest` 现在就不读取它们。
- **发布状态不带**：副本创建后是未发布的，需要自己发布。
- **页面上说明来源**：标题下写“从 {{name}} 复制，请填写新名称”。
- **原服务的模型已删除时**：模型留空，由现有的“请先选择模型”提示接手。
- **较早创建、没有记录配置的服务**：按钮不可用并说明原因，与“修改”的做法相同。列表数据里没有这个信息，因此从列表进入时，在创建页面显示服务器的说明和“从空白开始”的链接。
- **环境变量**：会原样带入，包括敏感值。能看到的人与编辑页面相同，不新增权限。

### 离开前确认

- **何时问**：当前内容与打开页面时不同。没改过，或改了又改回去，都不问。刚复制出来还没改，也不问。
- **拦住哪些离开方式**：取消、返回链接、侧边栏、面包屑、全局搜索、浏览器后退，用 React Router 的 `useBlocker`；刷新和关闭标签页，用浏览器自己的提示（`beforeunload`），文字由浏览器决定，不能自定义。
- **创建或保存成功后**直接跳转，不问。
- **确认框**：“离开此页面？已填写的内容不会保留。”按钮是“继续填写”和“离开”。沿用 `ConfirmDialog`，增加可选的取消按钮文字，否则“取消”会有歧义。
- 编辑页面共用这个表单，会得到同样的确认。其他表单（模型、调用方等）不在本次范围。
- 切换集群不离开页面，因此不问。

不做：配置模板、模型搜索、草稿自动保存、跨集群复制、显存估算。

## Patterns to Mirror

| Category | Source | Pattern |
|---|---|---|
| Read a recorded request | `ui/src/pages/model-serving/service-edit-page.tsx` | `getInferenceServiceRequest` + `formValuesFromRequest`，`gcTime: 0`，`retry: false` |
| Paths | `ui/src/lib/model-serving-paths.ts` | 所有地址从这里生成 |
| Disabled action | `ui/src/pages/model-serving/service-detail-page.tsx` “修改”按钮 | 不可用时由外层 `span` 说明原因 |
| Row action | `ui/src/pages/model-serving/services-page.tsx` `actions` | `ActionTable` 的 `Action` |
| Confirm | `ui/src/components/model-serving/confirm-dialog.tsx` | 共用确认框 |
| Navigation blocking | React Router 官方文档 `useBlocker` | `blocked` 时显示确认框，`proceed()` 或 `reset()`；需要 data router，项目已使用 `createBrowserRouter` |
| Tests | `ui/src/components/model-serving/service-config-form.test.tsx` | Vitest + Testing Library；`useBlocker` 不支持 `MemoryRouter`，改用 `createMemoryRouter` |

## Files to Change

| File | Action | Why |
|---|---|---|
| `ui/src/lib/model-serving-paths.ts` | UPDATE | 复制地址 |
| `ui/src/components/model-serving/service-form.ts` 及测试 | UPDATE | 从原配置得到副本的初始值 |
| `ui/src/pages/model-serving/service-create-page.tsx` 及测试 | UPDATE / CREATE | 读取原服务、说明来源、处理读取失败 |
| `ui/src/pages/model-serving/service-detail-page.tsx` 及测试 | UPDATE | 复制按钮 |
| `ui/src/pages/model-serving/services-page.tsx` 及测试 | UPDATE | 列表操作 |
| `ui/src/components/model-serving/leave-guard.tsx` 及测试 | CREATE | 拦住离开并显示确认框 |
| `ui/src/components/model-serving/service-config-form.tsx` 及测试 | UPDATE | 判断是否改过，成功后放行 |
| `ui/src/components/model-serving/confirm-dialog.tsx` | UPDATE | 可选的取消按钮文字 |
| `ui/src/i18n/locales/zh.json`, `en.json` | UPDATE | 新文案 |

## Tasks

### Task 0: 新建分支
- **Action**: 从 `main` 新建 `feat/service-copy-and-leave`，带入本计划。
- **Validate**: `git branch --show-current`

### Task 1: 副本的初始值
- **Action**: 先写测试：名称为空，其余与原配置相同；提交内容不含 RDMA 和传输方式；模型不存在时为空。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/service-form.test.ts`

### Task 2: 创建页面读取原服务
- **Action**: 先写测试：带参数时读取并填好、显示来源；读取失败时显示原因和“从空白开始”；不带参数时与现在相同；切换集群后内容还在。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/pages/model-serving/service-create-page.test.tsx`

### Task 3: 两个入口
- **Action**: 先写测试：详情页按钮和列表操作打开正确地址；没有记录配置的服务按钮不可用并说明原因。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/pages/model-serving`

### Task 4: 离开前确认
- **Action**: 先写测试：没改过直接离开；改过后询问；“继续填写”留在原页且内容还在；“离开”会离开；改回原样不问；创建和保存成功后不问；改过时才注册 `beforeunload`。再实现。
- **Validate**: `pnpm --dir ui exec vitest run src/components/model-serving/leave-guard.test.tsx src/components/model-serving/service-config-form.test.tsx`

### Task 5: 浏览器检查、完整检查、重新打分
- **Action**: 用示例数据检查：从详情和列表复制单机、PD、vGPU 服务；取消、后退、侧边栏、刷新；预览窗口打开时按后退。不向集群写入任何内容。运行下方检查后，请独立评审按同样 10 项标准打分，不告知目标分数，如实报告结果。再请产品负责人验收，之后提交和合并。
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
| 创建成功后仍弹出确认 | Medium | 跳转前先放行，创建和保存各写一个测试 |
| 没改过也弹出确认，变成打扰 | Medium | 与打开时的内容逐项比较，不用“碰过就算”；测试页面自动填值的情况 |
| 副本占用同一节点，GPU 不够 | Medium | 节点设置保留，由现有的 GPU 提示说明放不下 |
| 登录过期跳转登录页时，浏览器也会提示 | Low | 接受：这时内容确实会丢失 |
| 重新打分仍不到 30 | Medium | 如实报告；评审最看重的“每个模型需要几张 GPU”是下一个候选 |

## Acceptance

- [x] 能从详情页和列表复制服务，只填新名称就能预览并创建
- [x] 副本与原服务设置一致，不改动原服务
- [x] 不能复制时说明原因
- [x] 填过内容后离开会先确认，选“继续填写”内容不丢
- [x] 没改过、创建成功或保存成功时不弹确认
- [x] 全部检查通过，并完成重新打分（28/40，未达到 30 的目标）
- [x] 产品负责人在真实页面上验收
