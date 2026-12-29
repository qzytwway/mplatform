/// <reference types="@testing-library/jest-dom" />
import { SERVICE_OPTIONS } from '@/test/engines'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'

import { ServiceCreatePage } from './service-create-page'

const mocks = vi.hoisted(() => ({
  cluster: 'dev',
  getInferenceServiceRequest: vi.fn(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: mocks.cluster }),
}))
vi.mock('@/hooks/use-page-title', () => ({ usePageTitle: vi.fn() }))
vi.mock('@/components/selector/namespace-selector', () => ({
  NamespaceSelector: () => null,
}))
vi.mock('@/components/model-serving/service-scheduling-fields', () => ({
  ServiceSchedulingFields: () => null,
}))
vi.mock('@/lib/api/model-serving', () => ({
  getInferenceServiceRequest: mocks.getInferenceServiceRequest,
  useServiceOptions: () => ({ data: SERVICE_OPTIONS }),
  useServedModels: () => ({
    data: { items: [{ id: 1, name: 'qwen', type: 'chat' }] },
  }),
  useGPUNodes: () => ({ data: { items: [] } }),
  useModelServingStatus: () => ({ data: { lws: true, inferencePool: true } }),
  useGPUComponents: () => ({ data: { hami: { installed: false } } }),
}))

const recorded = {
  name: 'qwen',
  namespace: 'ai',
  modelId: 1,
  runtime: 'vllm',
  image: 'my/vllm:1',
  mode: 'single',
  replicas: 2,
  groupSize: 1,
  gpuCount: 4,
  extraArgs: null,
  env: [{ name: 'A', value: 'b' }],
}

function renderPage(url: string) {
  const router = createMemoryRouter(
    [
      {
        path: MODEL_SERVING_PATHS.serviceCreate,
        element: <ServiceCreatePage />,
      },
    ],
    { initialEntries: [url] }
  )
  const client = new QueryClient()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { router, client }
}

const COPY = MODEL_SERVING_PATHS.serviceCopy('dev', 'ai', 'qwen')
const field = (id: string) => document.getElementById(`inference-${id}`)

describe('ServiceCreatePage', () => {
  beforeEach(() => {
    mocks.cluster = 'dev'
    mocks.getInferenceServiceRequest.mockReset().mockResolvedValue(recorded)
  })

  it('starts blank without a service to copy', () => {
    renderPage(MODEL_SERVING_PATHS.serviceCreate)

    expect(mocks.getInferenceServiceRequest).not.toHaveBeenCalled()
    expect(field('gpu-count')).toHaveValue(1)
    expect(
      screen.getByText('modelServing.services.createDescription')
    ).toBeVisible()
  })

  it('starts from the service it copies, without its name', async () => {
    renderPage(COPY)

    expect(
      await screen.findByText('modelServing.services.copiedFrom')
    ).toBeVisible()
    expect(mocks.getInferenceServiceRequest).toHaveBeenCalledWith(
      'dev',
      'ai',
      'qwen'
    )
    await vi.waitFor(() => expect(field('gpu-count')).toHaveValue(4))
    expect(field('name')).toHaveValue('')
    expect(field('image')).toHaveValue('my/vllm:1')
    expect(field('env')).toHaveValue('A=b')
    expect(screen.getByRole('radio', { name: 'qwen' })).toBeChecked()
  })

  it('says why a service cannot be copied and offers a blank form', async () => {
    mocks.getInferenceServiceRequest.mockRejectedValue(new Error('too old'))
    renderPage(COPY)

    expect(await screen.findByText('too old')).toBeVisible()
    expect(screen.getByText('modelServing.services.copyFailed')).toBeVisible()
    expect(
      screen.queryByText('modelServing.services.copiedFrom')
    ).not.toBeInTheDocument()
    expect(field('name')).toBeNull()

    fireEvent.click(
      screen.getByRole('link', { name: 'modelServing.services.startBlank' })
    )
    await vi.waitFor(() => expect(field('name')).toHaveValue(''))
    expect(field('gpu-count')).toHaveValue(1)
  })

  it('keeps what was filled in when the cluster is switched', async () => {
    const { router, client } = renderPage(COPY)
    await vi.waitFor(() => expect(field('name')).not.toBeNull())
    fireEvent.change(field('name')!, { target: { value: 'qwen-b' } })

    // As the cluster provider does: every query is read again.
    mocks.cluster = 'prod'
    await act(() => client.invalidateQueries())
    await act(() => router.revalidate())

    expect(field('name')).toHaveValue('qwen-b')
    expect(field('gpu-count')).toHaveValue(4)
    for (const [cluster] of mocks.getInferenceServiceRequest.mock.calls)
      expect(cluster).toBe('dev')
  })
})
