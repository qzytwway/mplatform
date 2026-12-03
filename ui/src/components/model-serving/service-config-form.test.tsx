/// <reference types="@testing-library/jest-dom" />
import { SERVICE_OPTIONS, SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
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

// Opens a Radix Select from the keyboard, which jsdom supports, and picks
// an option.
function choose(label: string, option: string) {
  fireEvent.keyDown(screen.getByLabelText(label), { key: 'Enter' })
  fireEvent.click(screen.getByRole('option', { name: option }))
}

const imageInput = () => document.getElementById('inference-image')
const chooseMode = (mode: string) =>
  choose('modelServing.services.mode', `modelServing.services.modes.${mode}`)
const chooseRuntime = (runtime: string) =>
  choose('modelServing.services.runtime', runtime)

describe('ServiceConfigForm when creating', () => {
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
    cluster.rdmaResource = ''
    createInferenceService.mockResolvedValue({})
    previewInferenceService.mockResolvedValue({
      resources: [],
      deployment: { roles: [], rdma: 'none' },
    })
    render(
      <MemoryRouter>
        <ServiceConfigForm
          initial={defaultFormValues(VLLM_ENGINE)}
          options={SERVICE_OPTIONS}
        />
      </MemoryRouter>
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
    fireEvent.keyDown(screen.getByLabelText('modelServing.services.mode'), {
      key: 'Enter',
    })

    expect(
      screen.getByRole('option', { name: 'modelServing.services.modes.pd' })
    ).not.toHaveAttribute('aria-disabled', 'true')
  })

  it('says why Create is disabled until a model is chosen', () => {
    const create = screen.getByRole('button', {
      name: 'common.actions.create',
    })
    const reason = screen.getByText('modelServing.services.incomplete.model')

    expect(create).toBeDisabled()
    expect(create).toHaveAttribute('aria-describedby', reason.id)

    choose('modelServing.services.model', 'qwen (modelServing.modelTypes.chat)')
    expect(create).toBeEnabled()
    expect(create).not.toHaveAttribute('aria-describedby')
    expect(
      screen.queryByText('modelServing.services.incomplete.model')
    ).not.toBeInTheDocument()
  })

  it('says why the browser rejected the name, until it is edited', () => {
    const name = document.getElementById('inference-name') as HTMLInputElement
    // jsdom does not check maxLength, so the browser's verdict is set here.
    const reject = (validity: Partial<ValidityState>) => {
      Object.defineProperty(name, 'validity', {
        configurable: true,
        value: { valueMissing: false, tooLong: false, ...validity },
      })
      fireEvent.invalid(name)
    }

    reject({ tooLong: true })
    const error = screen.getByText('modelServing.services.nameTooLong')
    expect(name).toHaveAttribute('aria-invalid', 'true')
    expect(name).toHaveAttribute('aria-describedby', error.id)

    reject({ valueMissing: true })
    expect(
      screen.getByText('modelServing.services.nameRequired')
    ).toBeInTheDocument()

    fireEvent.change(name, { target: { value: 'qwen' } })
    expect(name).not.toHaveAttribute('aria-invalid')
    expect(
      screen.queryByText('modelServing.services.nameRequired')
    ).not.toBeInTheDocument()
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
      screen.getByRole('button', { name: 'common.actions.create' })
    const advanced = (index: number) =>
      fireEvent.click(
        screen.getAllByText('common.fields.advancedSettings')[index]
      )
    const setImage = (role: string, value: string) =>
      fireEvent.change(document.getElementById(`inference-${role}-image`)!, {
        target: { value },
      })
    choose('modelServing.services.model', 'qwen (modelServing.modelTypes.chat)')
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
    choose('modelServing.services.model', 'qwen (modelServing.modelTypes.chat)')
    chooseMode('pd')

    fireEvent.click(
      screen.getByRole('button', { name: 'common.actions.create' })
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
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
    updateInferenceService.mockResolvedValue({})
    render(
      <MemoryRouter>
        <ServiceConfigForm
          initial={formValuesFromRequest(recordedPD, SGLANG_ENGINE)}
          options={SERVICE_OPTIONS}
          editing
        />
      </MemoryRouter>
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

  it('saves the edited request under the service name', async () => {
    fireEvent.change(imageInput()!, { target: { value: 'my/sglang:next' } })
    // Nothing is scheduled yet, so the section starts closed.
    fireEvent.click(
      screen.getByRole('button', {
        name: 'modelServing.services.sections.advanced',
      })
    )
    fireEvent.change(document.getElementById('inference-tolerations')!, {
      target: { value: 'nvidia.com/gpu:NoSchedule' },
    })

    fireEvent.click(screen.getByRole('button', { name: 'common.actions.save' }))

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
  })
})
