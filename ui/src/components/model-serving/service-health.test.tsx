import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useServiceThroughput } from './service-health'

const queryPrometheusRange = vi.hoisted(() => vi.fn())

vi.mock('@/lib/api/prometheus', () => ({
  queryPrometheus: vi.fn(),
  queryPrometheusRange,
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'test' }),
}))

const stream = (service: string, values: [number, string][]) => ({
  metric: { namespace: 'ai', inference_service: service },
  values,
})

function render(step: number) {
  const client = new QueryClient()
  return renderHook(() => useServiceThroughput(0, 1200, step), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    ),
  })
}

describe('useServiceThroughput', () => {
  beforeEach(() => {
    queryPrometheusRange.mockReset()
    queryPrometheusRange.mockImplementation((query: string) =>
      Promise.resolve({
        resultType: 'matrix',
        result: query.includes('prompt_tokens')
          ? [
              stream('chat', [
                [600, '10'],
                [1200, '20'],
              ]),
              stream('embedding', [[600, '7']]),
            ]
          : [stream('chat', [[1200, '5']])],
      })
    )
  })

  it('adds up input and output tokens per service', async () => {
    const { result } = render(600)

    await waitFor(() => expect(result.current.data).toBeDefined())
    expect(result.current.data).toEqual(
      new Map([
        [
          'ai/chat',
          [
            [600, 10],
            [1200, 25],
          ],
        ],
        ['ai/embedding', [[600, 7]]],
      ])
    )
    expect(queryPrometheusRange).toHaveBeenCalledTimes(2)
  })

  it.each([
    [30, '[300s]'],
    [3600, '[3600s]'],
  ])('measures a %ds step over %s', async (step, window) => {
    render(step)

    await waitFor(() => expect(queryPrometheusRange).toHaveBeenCalledTimes(2))
    for (const [query, options] of queryPrometheusRange.mock.calls) {
      expect(query).toContain(window)
      expect(options).toMatchObject({ start: 0, end: 1200, step })
    }
  })
})
