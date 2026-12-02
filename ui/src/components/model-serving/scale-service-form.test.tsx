/// <reference types="@testing-library/jest-dom" />
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import {
  scaleInferenceService,
  type InferenceServiceDetail,
} from '@/lib/api/model-serving'

import { ScaleServiceForm } from './scale-service-form'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'test' }),
}))

vi.mock('@/lib/api/model-serving', () => ({
  scaleInferenceService: vi.fn(),
}))

const scale = vi.mocked(scaleInferenceService)

function pdService(): InferenceServiceDetail {
  return {
    name: 'qwen-pd',
    namespace: 'default',
    model: 'qwen',
    modelType: 'chat',
    runtime: 'sglang',
    sourceType: 'local',
    mode: 'pd',
    image: 'lmsysorg/sglang:v0.5',
    gpuCount: 1,
    groupSize: 1,
    roles: [
      { name: 'prefill', replicas: 1, readyReplicas: 1, ready: true },
      { name: 'decode', replicas: 1, readyReplicas: 1, ready: true },
      { name: 'router', replicas: 1, readyReplicas: 1, ready: true },
    ],
    ready: true,
    published: false,
    endpoint: 'http://qwen-pd.default.svc:8000/v1',
    createdAt: '2026-11-12T00:00:00Z',
    pods: [],
    deployment: {
      roles: [],
      rdma: 'none',
      transferBackend: 'mooncake-tcp',
      routing: 'llm-d',
    },
  }
}

function renderForm(service: InferenceServiceDetail) {
  const queryClient = new QueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <ScaleServiceForm service={service} maxRoleReplicas={100} />
      </MemoryRouter>
    </QueryClientProvider>
  )
  return { invalidate }
}

const field = (id: string) => {
  const input = document.getElementById(id)
  if (!input) throw new Error(`no field ${id}`)
  return input
}

const submit = () =>
  fireEvent.submit(
    screen.getByText('common.actions.scale').closest('form') as HTMLFormElement
  )

describe('ScaleServiceForm for PD services', () => {
  beforeEach(() => {
    scale.mockReset()
    scale.mockResolvedValue(pdService())
  })

  it('scales prefill and decode', async () => {
    renderForm(pdService())

    fireEvent.change(field('scale-decode-replicas'), {
      target: { value: '3' },
    })
    submit()

    await waitFor(() => expect(scale).toHaveBeenCalled())
    expect(scale).toHaveBeenCalledWith('test', 'default', 'qwen-pd', {
      prefillReplicas: 1,
      decodeReplicas: 3,
    })
  })

  it('never scales the llm-d router', async () => {
    renderForm(pdService())

    expect(document.getElementById('scale-router-replicas')).toBeNull()
    expect(
      screen.getByText('modelServing.services.llmdRouterFixed')
    ).toBeInTheDocument()
    submit()

    await waitFor(() => expect(scale).toHaveBeenCalled())
    expect(scale).toHaveBeenCalledWith('test', 'default', 'qwen-pd', {
      prefillReplicas: 1,
      decodeReplicas: 1,
    })
  })

  it('refreshes the service when scaling fails', async () => {
    scale.mockRejectedValue(new Error('router failed'))
    const { invalidate } = renderForm(pdService())

    submit()

    await waitFor(() =>
      expect(invalidate.mock.calls).toEqual([
        [{ queryKey: ['model-serving-services'] }],
      ])
    )
  })
})
