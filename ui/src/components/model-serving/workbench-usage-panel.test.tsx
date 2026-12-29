/// <reference types="@testing-library/jest-dom" />
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import { WorkbenchUsagePanel } from './workbench-usage-panel'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      values ? `${key} ${JSON.stringify(values)}` : key,
  }),
}))
vi.mock('@/components/observability/time-series-chart', () => ({
  TimeSeriesChart: ({
    series,
  }: {
    series: { key: string; points: number[][] }[]
  }) => <div>chart {JSON.stringify(series.map((s) => [s.key, s.points]))}</div>,
}))

type Props = Parameters<typeof WorkbenchUsagePanel>[0]

const item = {
  caller: 'app',
  model: 'qwen',
  requests: 10,
  inputTokens: 300,
  outputTokens: 100,
  avgDurationMs: 50,
}
const data = {
  configured: true,
  series: [],
  input: [[1, 300]] as [number, number][],
  output: [[1, 100]] as [number, number][],
}

function renderPanel(props: Partial<Props> = {}) {
  render(
    <MemoryRouter>
      <WorkbenchUsagePanel
        items={[item, { ...item, requests: 30, avgDurationMs: 90 }]}
        firstTokenSeconds={0.42}
        series={{ data, isLoading: false, error: null }}
        step={600}
        formatTokens={String}
        {...props}
      />
    </MemoryRouter>
  )
}

describe('WorkbenchUsagePanel', () => {
  it('adds up the usage and draws the input and output apart', () => {
    renderPanel()

    expect(screen.getByText('800')).toBeVisible()
    expect(screen.getByText('600')).toBeVisible()
    expect(screen.getByText('200')).toBeVisible()
    expect(screen.getByText('40')).toBeVisible()
    expect(
      screen.getByText('modelServing.workbench.avgDuration {"value":"80 ms"}')
    ).toBeVisible()
    expect(screen.getByText('420 ms')).toBeVisible()
    expect(
      screen.getByText('chart [["input",[[1000,300]]],["output",[[1000,100]]]]')
    ).toBeVisible()
  })

  it('says so when nothing was used or measured', () => {
    renderPanel({
      items: [],
      firstTokenSeconds: undefined,
      series: {
        data: { ...data, input: [], output: [] },
        isLoading: false,
        error: null,
      },
    })

    expect(screen.getByText('modelServing.usage.empty')).toBeVisible()
    expect(screen.getAllByText('modelServing.workbench.noData')).toHaveLength(2)
  })

  it('reports a failed series and keeps the totals', () => {
    renderPanel({
      series: {
        data: undefined,
        isLoading: false,
        error: new Error('prometheus is down'),
      },
    })

    expect(screen.getByText('prometheus is down')).toBeVisible()
    expect(screen.getByText('800')).toBeVisible()
  })

  it('shows only the fallback when usage cannot be read', () => {
    renderPanel({ fallback: <p>not configured</p> })

    expect(screen.getByText('not configured')).toBeVisible()
    expect(screen.queryByText('800')).toBeNull()
  })
})
