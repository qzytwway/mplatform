/// <reference types="@testing-library/jest-dom" />
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { UsageTrend } from './usage-trend'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      values ? `${key} ${JSON.stringify(values)}` : key,
  }),
}))
vi.mock('@/components/observability/time-series-chart', () => ({
  TimeSeriesChart: ({ series }: { series: { label: string }[] }) => (
    <div>chart of {series.map((item) => item.label).join(',')}</div>
  ),
}))

type Query = Parameters<typeof UsageTrend>[0]['usageSeries']

function renderTrend(query: Partial<Query>, step = 300) {
  render(
    <UsageTrend
      usageSeries={{ isLoading: false, error: null, ...query } as Query}
      step={step}
    />
  )
}

describe('UsageTrend', () => {
  it('draws one line per caller', () => {
    renderTrend({
      data: {
        configured: true,
        series: [{ caller: 'app-chatbot', points: [[1, 2]] }],
      },
    })

    expect(screen.getByText('chart of app-chatbot')).toBeVisible()
  })

  it('reports a failed query instead of saying there is no usage', () => {
    renderTrend({ error: new Error('prometheus is down') })

    expect(screen.getByText('prometheus is down')).toBeVisible()
    expect(screen.queryByText('modelServing.usage.empty')).toBeNull()
  })

  it('says there is no usage when the query returns no series', () => {
    renderTrend({ data: { configured: true, series: [] } })

    expect(screen.getByText('modelServing.usage.empty')).toBeVisible()
  })

  it('names a step shorter than a minute in seconds', () => {
    renderTrend({ data: { configured: true, series: [] } }, 30)

    expect(
      screen.getByText('modelServing.usage.trendHintSeconds {"seconds":30}')
    ).toBeVisible()
  })

  it('shows what stands in for the chart when usage cannot be read', () => {
    render(
      <UsageTrend
        usageSeries={{ isLoading: false, error: null } as Query}
        step={300}
        fallback={<p>prometheus is not configured</p>}
      />
    )

    expect(screen.getByText('prometheus is not configured')).toBeVisible()
  })
})
