/// <reference types="@testing-library/jest-dom" />
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { setInferenceServiceRunning } from '@/lib/api/model-serving'

import { ServiceDetailPage } from './service-detail-page'

const mocks = vi.hoisted(() => ({ service: {} as Record<string, unknown> }))

const service = (overrides: Record<string, unknown>) => ({
  name: 'qwen',
  namespace: 'default',
  model: 'qwen3',
  modelType: 'chat',
  runtime: 'vllm',
  mode: 'single',
  image: 'vllm',
  groupSize: 1,
  ready: true,
  stopped: false,
  published: false,
  roles: [{ name: 'default', replicas: 2, readyReplicas: 2, ready: true }],
  endpoint: 'http://qwen',
  createdAt: '2026-01-01T00:00:00Z',
  editable: true,
  pods: [],
  ...overrides,
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
}))
vi.mock('@/lib/api/model-serving-refresh', () => ({
  MODEL_SERVING_QUERIES: { services: 'services' },
  useRefreshAfter: () => vi.fn(),
}))
vi.mock('@/lib/api/model-serving', () => ({
  deleteInferenceService: vi.fn(),
  setInferenceServiceRunning: vi.fn(),
  useServiceOptions: () => ({ data: undefined }),
  useInferenceService: () => ({
    isLoading: false,
    error: null,
    data: mocks.service,
  }),
}))
vi.mock('@/components/model-serving/gpu-spec', () => ({
  formatGPUSpec: () => '1',
}))
vi.mock('@/components/model-serving/service-publish-card', () => ({
  ServicePublishCard: () => null,
}))

function CurrentURL() {
  const { pathname, search } = useLocation()
  return <output>{pathname + search}</output>
}

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={['/services/default/qwen']}>
        <Routes>
          <Route
            path="/services/:namespace/:name"
            element={<ServiceDetailPage />}
          />
          <Route path="*" element={<CurrentURL />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>
  )
}

describe('ServiceDetailPage', () => {
  beforeEach(() => vi.mocked(setInferenceServiceRunning).mockReset())

  it('stops a running Published service after a confirmation that warns its callers', async () => {
    mocks.service = service({ published: true })
    renderPage()

    expect(
      screen.queryByRole('button', { name: 'modelServing.services.start' })
    ).not.toBeInTheDocument()
    fireEvent.click(
      screen.getByRole('button', { name: 'modelServing.services.stop' })
    )

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(
      'modelServing.services.stopPublishedWarning'
    )
    expect(setInferenceServiceRunning).not.toHaveBeenCalled()
    fireEvent.click(
      within(dialog).getByRole('button', {
        name: 'modelServing.services.stop',
      })
    )
    await waitFor(() =>
      expect(setInferenceServiceRunning).toHaveBeenCalledWith(
        'dev',
        'default',
        'qwen',
        false
      )
    )
  })

  it('does not warn of callers when stopping an unpublished service', async () => {
    mocks.service = service({})
    renderPage()

    fireEvent.click(
      screen.getByRole('button', { name: 'modelServing.services.stop' })
    )

    expect(await screen.findByRole('dialog')).not.toHaveTextContent(
      'modelServing.services.stopPublishedWarning'
    )
  })

  it('shows a stopped service as Stopped and starts it without a confirmation', async () => {
    mocks.service = service({
      ready: false,
      stopped: true,
      roles: [
        {
          name: 'default',
          replicas: 0,
          readyReplicas: 0,
          ready: false,
          restoreReplicas: 2,
        },
      ],
    })
    renderPage()

    expect(
      screen.getByText('modelServing.workbench.status.stopped')
    ).toBeInTheDocument()
    expect(
      screen.queryByText('common.messages.notReady')
    ).not.toBeInTheDocument()
    expect(
      screen.getByText('modelServing.services.restores')
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'modelServing.services.stop' })
    ).not.toBeInTheDocument()
    fireEvent.click(
      screen.getByRole('button', { name: 'modelServing.services.start' })
    )

    await waitFor(() =>
      expect(setInferenceServiceRunning).toHaveBeenCalledWith(
        'dev',
        'default',
        'qwen',
        true
      )
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('disables Scale on a stopped service and says to start it first', async () => {
    mocks.service = service({ ready: false, stopped: true })
    renderPage()

    const scale = screen.getByRole('button', { name: 'common.actions.scale' })
    expect(scale).toBeDisabled()
    fireEvent.focus(scale.parentElement!)
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'modelServing.services.scaleStopped'
    )
  })

  it('leaves Scale enabled on a running service', () => {
    mocks.service = service({})
    renderPage()

    expect(
      screen.getByRole('button', { name: 'common.actions.scale' })
    ).toBeEnabled()
  })

  it('copies the service into a new one', () => {
    mocks.service = service({})
    renderPage()

    fireEvent.click(
      screen.getByRole('button', { name: 'modelServing.services.copy' })
    )

    expect(screen.getByRole('status')).toHaveTextContent(
      '/model-serving/services/create?cluster=dev&namespace=default&from=qwen'
    )
  })

  it('says why a service without a recorded configuration cannot be copied', () => {
    mocks.service = service({ editable: false })
    renderPage()

    const copy = screen.getByRole('button', {
      name: 'modelServing.services.copy',
    })
    expect(copy).toBeDisabled()
    expect(copy.parentElement).toHaveAttribute(
      'title',
      'modelServing.services.notCopyable'
    )
  })
})
