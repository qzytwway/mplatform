/// <reference types="@testing-library/jest-dom" />
import type { ReactNode } from 'react'
import { SERVICE_OPTIONS, SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { CreateInferenceServiceRequest } from '@/lib/api/model-serving'

import { ServiceConfigForm } from './service-config-form'
import { defaultFormValues, formValuesFromRequest } from './service-form'

const {
  createInferenceService,
  previewInferenceService,
  updateInferenceService,
  cluster,
} = vi.hoisted(() => ({
  createInferenceService: vi.fn(),
  previewInferenceService: vi.fn(),
  updateInferenceService: vi.fn(),
  cluster: { rdmaResource: '' },
}))

const { invalidateQueries } = vi.hoisted(() => ({
  invalidateQueries: vi.fn(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@tanstack/react-query', () => ({
  useQueryClient: () => ({ invalidateQueries }),
  // No PriorityClasses for the scheduling fields to list.
  useQuery: () => ({ data: undefined }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
}))
vi.mock('@/components/selector/namespace-selector', () => ({
  NamespaceSelector: () => null,
}))
vi.mock('@/lib/api/model-serving', () => ({
  createInferenceService,
  previewInferenceService,
  updateInferenceService,
  useServedModels: () => ({
    data: { items: [{ id: 1, name: 'qwen', type: 'chat' }] },
  }),
  useGPUNodes: () => ({ data: { items: [] } }),
  useModelServingStatus: () => ({
    data: {
      lws: true,
      disaggregatedSet: true,
      installed: true,
      chart: { name: 'lws' },
      // llm-d, which PD needs.
      inferencePool: true,
      rdmaResource: cluster.rdmaResource,
    },
  }),
  useGPUComponents: () => ({ data: { hami: { installed: false } } }),
}))

const VLLM_PD_IMAGE = VLLM_ENGINE.pdImage

const pick = (name: string) =>
  fireEvent.click(screen.getByRole('radio', { name }))
const imageInput = () => document.getElementById('inference-image')
const chooseModel = () => pick('qwen')
const chooseMode = (mode: string) => pick(`modelServing.services.modes.${mode}`)
const chooseRuntime = (runtime: string) => pick(runtime)
const moreSettings = () =>
  screen.getByRole('button', { name: /modelServing\.services\.panels\.more/ })

const button = (name: string) => screen.getByRole('button', { name })
const failure = (action: string) =>
  screen.queryByText(`modelServing.services.submitFailed.${action}`)
const changed = (key: string) =>
  screen.queryByText(`modelServing.services.changed.${key}`)

// Leaving is only confirmed under a data router, which the app uses.
let router: ReturnType<typeof createMemoryRouter>
function renderForm(form: ReactNode) {
  router = createMemoryRouter(
    [
      { path: '/form', element: form },
      { path: '*', element: null },
    ],
    { initialEntries: ['/form'] }
  )
  render(<RouterProvider router={router} />)
}
const CONFIRM = 'modelServing.services.editConfirm.confirm'
const leave = () => act(() => router.navigate('/elsewhere'))
const path = () => router.state.location.pathname
const leaveDialog = () =>
  screen.queryByText('modelServing.services.leave.title')

describe('ServiceConfigForm when creating', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
    cluster.rdmaResource = ''
    createInferenceService.mockResolvedValue({})
    previewInferenceService.mockResolvedValue({
      resources: [],
      deployment: { roles: [], rdma: 'none' },
    })
    renderForm(
      <ServiceConfigForm
        initial={defaultFormValues(VLLM_ENGINE)}
        options={SERVICE_OPTIONS}
      />
    )
  })

  it('pins the vLLM image in PD mode until the image is edited', () => {
    expect(imageInput()).toHaveValue('vllm/vllm-openai:latest')

    chooseMode('pd')
    expect(imageInput()).toHaveValue(VLLM_PD_IMAGE)

    chooseMode('single')
    expect(imageInput()).toHaveValue('vllm/vllm-openai:latest')

    fireEvent.change(imageInput()!, { target: { value: 'my/vllm:dev' } })
    chooseMode('pd')
    expect(imageInput()).toHaveValue('my/vllm:dev')
  })

  it('says which network a service that spans nodes runs over', () => {
    const line = (key: string) =>
      screen.queryByText(`modelServing.services.${key}`)
    fireEvent.click(moreSettings())
    // A single node talks to no other.
    expect(line('networkPlain')).not.toBeInTheDocument()

    chooseMode('multi')
    expect(line('networkPlain')).toBeVisible()
    expect(line('networkRDMA')).not.toBeInTheDocument()

    cluster.rdmaResource = 'rdma/hca'
    chooseMode('pd')
    expect(line('networkRDMA')).toBeVisible()
    expect(line('networkPlain')).not.toBeInTheDocument()
    // Nothing about the network is chosen.
    expect(
      screen.queryByLabelText('modelServing.services.rdma')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByLabelText('modelServing.services.transferBackend')
    ).not.toBeInTheDocument()
  })

  it('offers PD with vLLM', () => {
    expect(
      screen.getByRole('radio', { name: 'modelServing.services.modes.pd' })
    ).toBeEnabled()
  })

  it('says why Create is disabled until a model is chosen', () => {
    const create = screen.getByRole('button', {
      name: 'modelServing.services.preview.open',
    })
    const reason = screen.getByText('modelServing.services.incomplete.model')

    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('aria-describedby', reason.id)

    chooseModel()
    expect(create).toBeEnabled()
    expect(create).not.toHaveAttribute('aria-describedby')
    expect(
      screen.queryByText('modelServing.services.incomplete.model')
    ).not.toBeInTheDocument()
  })

  it('says under the name why it was rejected, until it is edited', () => {
    const name = document.getElementById('inference-name') as HTMLInputElement
    const missing = 'modelServing.services.fieldErrors.missing'
    chooseModel()

    fireEvent.click(button('modelServing.services.preview.open'))
    expect(previewInferenceService).not.toHaveBeenCalled()
    expect(name).toHaveFocus()
    expect(name).toHaveAccessibleDescription(missing)

    fireEvent.change(name, { target: { value: 'Qwen' } })
    expect(name).not.toHaveAttribute('aria-invalid')

    fireEvent.click(button('modelServing.services.preview.open'))
    expect(name).toHaveAccessibleDescription('modelServing.services.nameFormat')
  })

  it('unfolds the settings and moves to the one that is wrong', () => {
    chooseModel()
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen' },
    })
    fireEvent.change(imageInput()!, { target: { value: '' } })
    expect(imageInput()).not.toBeVisible()

    fireEvent.click(button('modelServing.services.preview.open'))
    expect(imageInput()).toBeVisible()
    expect(imageInput()).toHaveFocus()
  })

  it('checks the settings of a PD role that is folded', () => {
    const cpu = () => document.getElementById('inference-decode-cpu')
    chooseModel()
    chooseMode('pd')
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen' },
    })
    fireEvent.change(cpu()!, { target: { value: '8 cores' } })
    expect(cpu()).not.toBeVisible()

    fireEvent.click(button('modelServing.services.preview.open'))
    expect(previewInferenceService).not.toHaveBeenCalled()
    expect(cpu()).toBeVisible()
    expect(cpu()).toHaveFocus()
    expect(cpu()).toHaveAccessibleDescription(
      'modelServing.services.fieldErrors.cpu'
    )
  })

  it('keeps why the preview failed next to the button', async () => {
    chooseModel()
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen' },
    })
    previewInferenceService.mockRejectedValueOnce(new Error('bad request'))
    fireEvent.click(button('modelServing.services.preview.open'))

    expect(await screen.findByText('bad request')).toBeVisible()
    expect(failure('preview')).toBeVisible()

    fireEvent.click(button('modelServing.services.preview.open'))
    expect(failure('preview')).not.toBeInTheDocument()
    await screen.findByRole('dialog')
  })

  it('keeps why creating failed in the dialog, and after leaving it', async () => {
    chooseModel()
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen' },
    })
    fireEvent.click(button('modelServing.services.preview.open'))
    const dialog = await screen.findByRole('dialog')
    createInferenceService.mockRejectedValueOnce(new Error('already exists'))
    fireEvent.click(button('modelServing.services.preview.confirm'))

    expect(await screen.findByText('already exists')).toBeVisible()
    expect(dialog).toContainElement(failure('create'))

    fireEvent.click(button('modelServing.services.preview.back'))
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(failure('create')).toBeVisible()
    await waitFor(() =>
      expect(button('modelServing.services.preview.open')).toHaveFocus()
    )
  })

  it('says what else a choice changed, until the next choice', () => {
    fireEvent.change(document.getElementById('inference-toolCallParser')!, {
      target: { value: 'hermes' },
    })
    expect(changed('parsers')).not.toBeInTheDocument()

    chooseRuntime('SGLang')
    expect(changed('parsers')).toBeVisible()
    expect(changed('parsers')!.closest('[aria-live]')).not.toBeNull()

    chooseMode('multi')
    expect(changed('parsers')).not.toBeInTheDocument()
  })

  it('introduces the engine that is chosen', () => {
    const hint = (name: string) =>
      screen.queryByText(`modelServing.services.engineHints.${name}`)
    expect(hint('vllm')).toBeVisible()
    chooseRuntime('SGLang')
    expect(hint('sglang')).toBeVisible()
    expect(hint('vllm')).not.toBeInTheDocument()
  })

  it('follows the runtime in PD mode', () => {
    const prefillNodes = () =>
      document.getElementById('inference-prefill-group-size')
    chooseMode('pd')

    chooseRuntime('SGLang')
    expect(imageInput()).toHaveValue('lmsysorg/sglang:latest')
    fireEvent.change(prefillNodes()!, { target: { value: '2' } })
    expect(prefillNodes()).toHaveValue(2)

    chooseRuntime('vLLM')
    expect(imageInput()).toHaveValue(VLLM_PD_IMAGE)
    expect(prefillNodes()).toHaveValue(1)
    expect(prefillNodes()).toBeDisabled()
  })

  it('blocks vLLM PD roles that run different images', () => {
    const create = () =>
      screen.getByRole('button', { name: 'modelServing.services.preview.open' })
    const advanced = (index: number) =>
      fireEvent.click(
        screen.getAllByText('common.fields.advancedSettings')[index]
      )
    const setImage = (role: string, value: string) =>
      fireEvent.change(document.getElementById(`inference-${role}-image`)!, {
        target: { value },
      })
    chooseModel()
    chooseMode('pd')
    expect(create()).toBeEnabled()

    advanced(0)
    setImage('prefill', 'my/vllm:nixl')
    expect(create()).toBeDisabled()

    // Both roles may override the image, as long as they agree.
    advanced(1)
    setImage('decode', 'my/vllm:nixl')
    expect(create()).toBeEnabled()

    // SGLang only warns.
    setImage('decode', '')
    expect(create()).toBeDisabled()
    chooseRuntime('SGLang')
    expect(create()).toBeEnabled()
  })

  it('creates a vLLM PD service without choosing its network', async () => {
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen-pd' },
    })
    chooseModel()
    chooseMode('pd')

    fireEvent.click(
      screen.getByRole('button', { name: 'modelServing.services.preview.open' })
    )
    // Creating shows the preview first; only confirming it creates.
    const confirm = await screen.findByRole('button', {
      name: 'modelServing.services.preview.confirm',
    })
    expect(previewInferenceService).toHaveBeenCalledOnce()
    expect(createInferenceService).not.toHaveBeenCalled()
    fireEvent.click(confirm)

    await waitFor(() => expect(createInferenceService).toHaveBeenCalledOnce())
    await waitFor(() =>
      expect(invalidateQueries.mock.calls).toEqual([
        [{ queryKey: ['model-serving-services'] }],
      ])
    )
    const [cluster, request] = createInferenceService.mock.calls[0]
    expect(cluster).toBe('dev')
    expect(request).toMatchObject({
      name: 'qwen-pd',
      modelId: 1,
      runtime: 'vllm',
      image: VLLM_PD_IMAGE,
      mode: 'pd',
      gpuCount: 0,
      pd: {
        prefill: { replicas: 1, groupSize: 1, gpuCount: 1 },
        decode: { replicas: 1, groupSize: 1, gpuCount: 1 },
      },
    })
    expect(request).not.toHaveProperty('rdma')
    expect(request.pd).not.toHaveProperty('transferBackend')
    expect(request.pd).not.toHaveProperty('ibDevices')
    // What was filled in is kept by the service, so leaving is not asked.
    await waitFor(() =>
      expect(path()).toBe('/model-serving/services/default/qwen-pd')
    )
    expect(leaveDialog()).not.toBeInTheDocument()
  })

  it('asks before leaving only while something differs', async () => {
    const name = document.getElementById('inference-name')!
    fireEvent.change(name, { target: { value: 'qwen' } })
    name.focus()
    await leave()
    expect(leaveDialog()).toBeVisible()
    expect(name).not.toHaveFocus()
    fireEvent.click(button('modelServing.services.leave.stay'))
    await waitFor(() => expect(name).toHaveFocus())
    expect(path()).toBe('/form')
    expect(name).toHaveValue('qwen')

    // Put back as it was, choices included.
    chooseMode('pd')
    chooseMode('single')
    fireEvent.change(name, { target: { value: '' } })
    await leave()
    expect(path()).toBe('/elsewhere')
  })

  it('asks over the open preview, which staying keeps', async () => {
    chooseModel()
    fireEvent.change(document.getElementById('inference-name')!, {
      target: { value: 'qwen' },
    })
    fireEvent.click(button('modelServing.services.preview.open'))
    await screen.findByText('modelServing.services.preview.title')

    await leave()
    fireEvent.click(button('modelServing.services.leave.stay'))
    await waitFor(() => expect(leaveDialog()).not.toBeInTheDocument())
    expect(
      screen.getByText('modelServing.services.preview.title')
    ).toBeVisible()
  })
})

const pdRole = {
  replicas: 2,
  groupSize: 1,
  gpuCount: 4,
  extraArgs: [],
  image: '',
  cpu: '',
  memory: '',
  env: [],
  nodeSelector: {},
  tolerations: [],
}

const recordedPD: CreateInferenceServiceRequest = {
  name: 'qwen-pd',
  namespace: 'ai',
  modelId: 1,
  runtime: 'sglang',
  image: 'lmsysorg/sglang:latest',
  mode: 'pd',
  replicas: 0,
  groupSize: 1,
  gpuCount: 0,
  cpu: '',
  memory: '',
  nodeName: '',
  extraArgs: [],
  env: [],
  nodeSelector: {},
  tolerations: [],
  priorityClassName: '',
  pd: {
    prefill: pdRole,
    decode: { ...pdRole, replicas: 3 },
    transferBackend: 'mooncake-tcp',
    ibDevices: '',
  },
  routing: 'llm-d',
  llmd: {},
}

describe('ServiceConfigForm when editing', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
    updateInferenceService.mockResolvedValue({})
    renderForm(
      <ServiceConfigForm
        initial={formValuesFromRequest(recordedPD, SGLANG_ENGINE)}
        options={SERVICE_OPTIONS}
        editing
      />
    )
  })

  it('keeps what cannot change and leaves replicas to scaling', () => {
    expect(document.getElementById('inference-name')).toHaveValue('qwen-pd')
    expect(document.getElementById('inference-name')).toBeDisabled()
    for (const label of [
      'modelServing.services.model',
      'modelServing.services.runtime',
      'modelServing.services.mode',
    ])
      expect(screen.getByLabelText(label)).toBeDisabled()
    for (const id of [
      'inference-prefill-replicas',
      'inference-decode-replicas',
    ])
      expect(document.getElementById(id)).toBeNull()
    expect(screen.getByText('modelServing.services.editWarning')).toBeVisible()
    expect(
      screen.getByText('modelServing.services.editPDWarning')
    ).toBeVisible()
  })

  it('says nothing of the cluster network, as an edit keeps the service on its own', () => {
    expect(
      screen.queryByText('modelServing.services.networkPlain')
    ).not.toBeInTheDocument()
  })

  it('keeps why saving failed next to the button', async () => {
    updateInferenceService.mockRejectedValueOnce(new Error('conflict'))
    fireEvent.click(button('common.actions.save'))
    const dialog = screen.getByRole('dialog')
    fireEvent.click(button(CONFIRM))

    expect(await screen.findByText('conflict')).toBeVisible()
    expect(dialog).toContainElement(failure('save'))

    fireEvent.click(button('modelServing.services.preview.back'))
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(failure('save')).toBeVisible()
  })

  it('saves nothing until the edit is confirmed, and keeps it on going back', async () => {
    fireEvent.change(imageInput()!, { target: { value: 'my/sglang:next' } })
    fireEvent.click(button('common.actions.save'))
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getByText('my/sglang:next')).toBeVisible()
    expect(updateInferenceService).not.toHaveBeenCalled()

    fireEvent.click(button('modelServing.services.preview.back'))
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
    expect(updateInferenceService).not.toHaveBeenCalled()
    expect(imageInput()).toHaveValue('my/sglang:next')
    await waitFor(() => expect(button('common.actions.save')).toHaveFocus())
  })

  it('checks the fields before it asks to confirm', () => {
    fireEvent.change(imageInput()!, { target: { value: '' } })
    fireEvent.click(button('common.actions.save'))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(imageInput()).toHaveFocus()
  })

  it('asks before leaving over the open dialog', async () => {
    fireEvent.change(imageInput()!, { target: { value: 'my/sglang:next' } })
    fireEvent.click(button('common.actions.save'))
    await leave()
    expect(leaveDialog()).toBeVisible()
    fireEvent.click(button('modelServing.services.leave.stay'))
    await waitFor(() => expect(leaveDialog()).not.toBeInTheDocument())
    expect(button(CONFIRM)).toBeVisible()
  })

  it('saves the edited request under the service name', async () => {
    fireEvent.change(imageInput()!, { target: { value: 'my/sglang:next' } })
    // An edited service may have set any of it, so it starts open.
    expect(moreSettings()).toHaveAttribute('aria-expanded', 'true')
    fireEvent.change(document.getElementById('inference-tolerations')!, {
      target: { value: 'nvidia.com/gpu:NoSchedule' },
    })

    fireEvent.click(button('common.actions.save'))
    fireEvent.click(button(CONFIRM))

    await waitFor(() => expect(updateInferenceService).toHaveBeenCalledOnce())
    const [cluster, namespace, name, request] =
      updateInferenceService.mock.calls[0]
    expect([cluster, namespace, name]).toEqual(['dev', 'ai', 'qwen-pd'])
    // What the cluster's network decides was recorded, and is not sent back.
    const { prefill, decode } = recordedPD.pd!
    expect(request).toEqual({
      ...recordedPD,
      pd: { prefill, decode },
      image: 'my/sglang:next',
      tolerations: [
        { key: 'nvidia.com/gpu', operator: 'Exists', effect: 'NoSchedule' },
      ],
    })
    await waitFor(() =>
      expect(path()).toBe('/model-serving/services/ai/qwen-pd')
    )
    expect(leaveDialog()).not.toBeInTheDocument()
  })

  it('asks before dropping an edit', async () => {
    fireEvent.change(imageInput()!, { target: { value: 'my/sglang:next' } })
    await leave()
    expect(leaveDialog()).toBeVisible()
    fireEvent.click(button('modelServing.services.leave.confirm'))
    await waitFor(() => expect(path()).toBe('/elsewhere'))
  })
})
