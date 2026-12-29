/// <reference types="@testing-library/jest-dom" />
import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import { ServicesPage } from './services-page'

const service = (name: string, ready: boolean) => ({
  name,
  namespace: 'default',
  model: name,
  modelType: 'chat',
  runtime: 'vllm',
  mode: 'single',
  published: false,
  ready,
  roles: [],
  endpoint: `http://${name}`,
  createdAt: '2026-01-01T00:00:00Z',
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
}))
vi.mock('@/lib/api/model-serving-refresh', () => ({
  useRefreshAfter: () => vi.fn(),
}))
vi.mock('@/lib/api/model-serving', () => ({
  deleteInferenceService: vi.fn(),
  useModelServingStatus: () => ({ data: { lws: true } }),
  useServiceOptions: () => ({ data: undefined }),
  useInferenceServices: () => ({
    isLoading: false,
    error: null,
    data: {
      items: [
        { ...service('parked', false), stopped: true },
        service('healthy', true),
        service('queued', true),
        service('down', false),
      ],
    },
  }),
}))
vi.mock('@/components/model-serving/service-health', async (original) => ({
  ...(await original<
    typeof import('@/components/model-serving/service-health')
  >()),
  useServiceHealth: () => ({
    data: new Map([['default/queued', { queued: 12 }]]),
  }),
}))
vi.mock('@/components/model-serving/gpu-spec', () => ({
  formatGPUSpec: () => '1',
}))
vi.mock('@/components/model-serving/lws-card', () => ({ LWSCard: () => null }))
vi.mock('@/components/model-serving/llmd-card', () => ({
  LLMDCard: () => null,
}))

function CurrentURL() {
  const { pathname, search } = useLocation()
  return <output>{pathname + search}</output>
}

describe('ServicesPage', () => {
  it('lists the services that need attention first, each with its status', () => {
    render(
      <MemoryRouter>
        <ServicesPage />
      </MemoryRouter>
    )

    const rows = screen.getAllByRole('row').slice(1)
    expect(rows.map((row) => row.textContent)).toEqual([
      expect.stringMatching(/status\.notReady.*down/),
      expect.stringMatching(/status\.attention.*queued/),
      expect.stringMatching(/status\.ok.*healthy/),
      expect.stringMatching(/status\.stopped.*parked/),
    ])
  })

  it('copies a service from its row', async () => {
    render(
      <MemoryRouter>
        <ServicesPage />
        <CurrentURL />
      </MemoryRouter>
    )

    // The first row is the service that is down.
    fireEvent.keyDown(
      screen.getAllByRole('button', { name: 'common.fields.actions' })[0],
      { key: 'Enter' }
    )
    fireEvent.click(
      await screen.findByRole('menuitem', {
        name: 'modelServing.services.copy',
      })
    )

    expect(screen.getByRole('status')).toHaveTextContent(
      '/model-serving/services/create?cluster=dev&namespace=default&from=down'
    )
  })
})
