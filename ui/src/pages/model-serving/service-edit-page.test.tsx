/// <reference types="@testing-library/jest-dom" />
import { SERVICE_OPTIONS } from '@/test/engines'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ServiceEditPage } from './service-edit-page'

const mocks = vi.hoisted(() => ({
  getInferenceServiceRequest: vi.fn(),
  service: {} as { data?: object; isError: boolean },
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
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
  useInferenceService: () => mocks.service,
  useServiceOptions: () => ({ data: SERVICE_OPTIONS }),
  useServedModels: () => ({
    data: { items: [{ id: 1, name: 'qwen', type: 'chat' }] },
  }),
  // Full, half of it with the service's own pod.
  useGPUNodes: () => ({
    data: {
      items: [
        {
          name: 'gpu-a',
          product: '',
          mode: 'whole',
          capacity: 8,
          allocatable: 8,
          allocated: 8,
          ready: true,
        },
      ],
    },
  }),
  useModelServingStatus: () => ({ data: { lws: true, inferencePool: true } }),
  useGPUComponents: () => ({ data: { hami: { installed: false } } }),
}))

const detail = {
  stopped: false,
  published: false,
  roles: [{ name: 'default', replicas: 1, readyReplicas: 1, ready: true }],
  pods: [{ name: 'qwen-0', node: 'gpu-a', gpus: 4, gpuMode: 'whole' }],
}

const summary = (key: string) =>
  screen.queryByText(`modelServing.services.gpuSummary.${key}`)
const gpuCount = () => document.getElementById('inference-gpu-count')

async function renderPage() {
  const router = createMemoryRouter(
    [{ path: '/:namespace/:name/edit', element: <ServiceEditPage /> }],
    { initialEntries: ['/ai/qwen/edit'] }
  )
  render(
    <QueryClientProvider client={new QueryClient()}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await vi.waitFor(() => expect(gpuCount()).toHaveValue(4))
}

describe('ServiceEditPage', () => {
  beforeEach(() => {
    mocks.service = { data: detail, isError: false }
    mocks.getInferenceServiceRequest.mockResolvedValue({
      name: 'qwen',
      namespace: 'ai',
      modelId: 1,
      runtime: 'vllm',
      image: 'my/vllm:1',
      mode: 'single',
      replicas: 1,
      groupSize: 1,
      gpuCount: 4,
    })
  })

  it('counts the GPUs the service holds as free for it', async () => {
    await renderPage()
    expect(summary('fits')).toBeVisible()

    fireEvent.change(gpuCount()!, { target: { value: '5' } })
    expect(summary('fits')).not.toBeInTheDocument()
    expect(summary('noneFit')).toBeVisible()
  })

  it('goes by the replicas the service has now', async () => {
    mocks.service.data = {
      ...detail,
      roles: [{ ...detail.roles[0], replicas: 2 }],
    }
    await renderPage()
    expect(summary('partialEditing')).toBeVisible()
  })

  it('says a stopped service needs its GPUs later', async () => {
    mocks.service.data = { ...detail, stopped: true, pods: [] }
    await renderPage()
    expect(summary('whenStarted')).toBeVisible()
  })

  it('does not guess while the service could not be read', async () => {
    mocks.service = { isError: true }
    await renderPage()
    expect(summary('unknownService')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'common.actions.save' })
    ).toBeEnabled()
  })
})
