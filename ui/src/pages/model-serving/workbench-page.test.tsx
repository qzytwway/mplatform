/// <reference types="@testing-library/jest-dom" />
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { WorkbenchPage } from './workbench-page'

const api = vi.hoisted(() => ({
  gpus: {} as object,
  usage: {} as object,
  throughput: {} as object,
}))

const loaded = (data: unknown) => ({ data, isLoading: false, error: null })
const failed = (message: string) => ({
  data: undefined,
  isLoading: false,
  error: new Error(message),
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key, i18n: { language: 'en' } }),
}))
vi.mock('@/lib/api/model-gateway', () => ({
  useModelCallers: () =>
    loaded({
      items: [{ id: 1, name: 'app', enabled: true, tokensPerMinute: 100 }],
    }),
}))
vi.mock('@/lib/api/model-serving', () => ({
  useGPUNodes: () => api.gpus,
  useInferenceServices: () => loaded({ items: [] }),
  useModelServingStatus: () => loaded({ lws: true }),
}))
vi.mock('@/lib/api/model-usage', () => ({
  useModelUsage: () => api.usage,
  useModelUsageSeries: () =>
    loaded({
      configured: true,
      series: [{ caller: 'app', points: [[1, 95]] }],
      input: [],
      output: [],
    }),
}))
vi.mock('@/lib/api/prometheus', () => ({
  usePrometheusQuery: () => loaded(undefined),
}))
vi.mock('@/components/model-serving/service-health', async (original) => ({
  ...(await original<
    typeof import('@/components/model-serving/service-health')
  >()),
  useServiceHealth: () => loaded(new Map()),
  useServiceThroughput: () => api.throughput,
}))
vi.mock('@/components/model-serving/workbench-attention', () => ({
  WorkbenchAttention: ({
    failedSources,
  }: {
    failedSources: { name: string }[]
  }) => (
    <h2>attention {failedSources.map((source) => source.name).join(',')}</h2>
  ),
}))
vi.mock('@/components/observability/observability-unavailable', () => ({
  ObservabilityUnavailable: () => <p>no prometheus</p>,
}))

function renderPage() {
  render(
    <MemoryRouter>
      <WorkbenchPage />
    </MemoryRouter>
  )
  return screen
    .getAllByRole('heading', { level: 2 })
    .map((heading) => heading.textContent?.trim())
}

const PANELS = [
  'modelServing.workbench.tokens',
  'nav.gpuResources',
  'nav.inferenceServices',
  'modelServing.workbench.modelRanking',
  'modelServing.workbench.callerLimits',
]

describe('WorkbenchPage', () => {
  beforeEach(() => {
    api.gpus = loaded({ items: [] })
    api.throughput = loaded(new Map())
    api.usage = loaded({
      configured: true,
      items: [
        {
          caller: 'app',
          model: 'qwen',
          requests: 1,
          inputTokens: 5,
          outputTokens: 2,
          avgDurationMs: 1,
        },
      ],
    })
  })

  it('leads with what needs attention, then the charts', () => {
    expect(renderPage()).toEqual(['attention', ...PANELS])
    expect(screen.getByText('qwen')).toBeVisible()
    expect(screen.getByText('modelServing.workbench.nearLimit')).toBeVisible()
  })

  it('keeps the other panels when the GPU nodes cannot be read', () => {
    api.gpus = failed('forbidden')

    expect(renderPage()).toEqual(['attention nav.gpuResources', ...PANELS])
    expect(screen.getByText('forbidden')).toBeVisible()
    expect(screen.getByText('qwen')).toBeVisible()
  })

  it('says that the inference metrics failed when only the trends did', () => {
    api.throughput = failed('timeout')

    expect(renderPage()).toEqual([
      'attention modelServing.workbench.attention.metrics',
      ...PANELS,
    ])
  })

  it('explains the missing usage once when Prometheus is not configured', () => {
    api.usage = loaded({ configured: false, items: [] })

    expect(renderPage()).toEqual(['attention', ...PANELS])
    expect(screen.getAllByText('no prometheus')).toHaveLength(1)
  })
})
