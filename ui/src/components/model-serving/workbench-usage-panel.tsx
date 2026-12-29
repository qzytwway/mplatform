import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import type { ModelUsageItem, ModelUsageSeries } from '@/lib/api/model-usage'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'
import type { TimeSeries } from '@/components/observability/time-series'
import { TimeSeriesChart } from '@/components/observability/time-series-chart'

import { formatMs } from './service-health'
import { SoftPanel } from './soft-panel'

const SECONDS_PER_MINUTE = 60
const CHART_HEIGHT = 320

const INPUT = { color: 'var(--chart-1)', swatch: 'bg-chart-1' }
const OUTPUT = { color: 'var(--chart-4)', swatch: 'bg-chart-4' }

interface WorkbenchUsagePanelProps {
  items: ModelUsageItem[]
  // The P95 time to first token, or undefined when nothing was measured.
  firstTokenSeconds: number | undefined
  series: {
    data: ModelUsageSeries | undefined
    isLoading: boolean
    error: unknown
  }
  // The seconds each point of the series covers.
  step: number
  formatTokens: (value: number) => string
  // Shown in place of everything when usage cannot be read at all.
  fallback?: ReactNode
}

// Shows the tokens all callers used, with the input and output over time.
export function WorkbenchUsagePanel({
  items,
  firstTokenSeconds,
  series,
  step,
  formatTokens,
  fallback,
}: WorkbenchUsagePanelProps) {
  const { t } = useTranslation()
  const text = (key: string, values?: Record<string, unknown>) =>
    t(`modelServing.workbench.${key}`, values)

  const totals = items.reduce(
    (sum, item) => ({
      input: sum.input + item.inputTokens,
      output: sum.output + item.outputTokens,
      requests: sum.requests + item.requests,
      durationMs: sum.durationMs + item.avgDurationMs * item.requests,
    }),
    { input: 0, output: 0, requests: 0, durationMs: 0 }
  )
  const inputLabel = t('modelServing.usage.inputTokens')
  const outputLabel = t('modelServing.usage.outputTokens')

  const lines = useMemo<TimeSeries[]>(
    () =>
      [
        { key: 'input', label: inputLabel, points: series.data?.input ?? [] },
        {
          key: 'output',
          label: outputLabel,
          points: series.data?.output ?? [],
        },
      ].map(({ key, label, points }) => ({
        key,
        label,
        metric: {},
        color: key === 'input' ? INPUT.color : OUTPUT.color,
        points: points.map(
          ([time, tokens]) => [time * 1000, tokens] as [number, number]
        ),
      })),
    [series.data, inputLabel, outputLabel]
  )

  const renderChart = () => {
    if (series.isLoading)
      return <Skeleton className="w-full" style={{ height: CHART_HEIGHT }} />
    const message = series.error
      ? translateError(series.error, t)
      : lines.every((line) => line.points.length === 0)
        ? t('modelServing.usage.empty')
        : undefined
    if (message)
      return (
        <p
          className={`flex items-center justify-center text-center text-sm ${series.error ? 'text-destructive' : 'text-muted-foreground'}`}
          style={{ height: CHART_HEIGHT }}
        >
          {message}
        </p>
      )
    return (
      <div role="group" aria-label={text('usageChart')}>
        <TimeSeriesChart
          series={lines}
          formatValue={formatTokens}
          height={CHART_HEIGHT}
          filled
        />
      </div>
    )
  }

  return (
    <SoftPanel
      title={text('tokens')}
      hint={
        step < SECONDS_PER_MINUTE
          ? t('modelServing.usage.trendHintSeconds', { seconds: step })
          : t('modelServing.usage.trendHint', {
              minutes: step / SECONDS_PER_MINUTE,
            })
      }
      link={{ to: MODEL_SERVING_PATHS.usage, label: text('viewUsage') }}
    >
      {fallback ?? (
        <>
          <div className="flex flex-wrap items-end gap-x-10 gap-y-4">
            <p className="font-mono text-4xl leading-none font-semibold tabular-nums">
              {formatTokens(totals.input + totals.output)}
            </p>
            <Figure
              label={text('requests')}
              value={Math.round(totals.requests).toLocaleString()}
              detail={
                totals.requests
                  ? text('avgDuration', {
                      value: formatMs(totals.durationMs / totals.requests),
                    })
                  : text('noData')
              }
            />
            <Figure
              label={text('ttft')}
              value={
                firstTokenSeconds === undefined
                  ? '-'
                  : formatMs(firstTokenSeconds * 1000)
              }
              detail={
                firstTokenSeconds === undefined
                  ? text('noData')
                  : text('ttftHint')
              }
            />
            <ul className="ml-auto flex flex-wrap gap-x-5 gap-y-1 text-sm">
              {[
                { label: inputLabel, value: totals.input, ...INPUT },
                { label: outputLabel, value: totals.output, ...OUTPUT },
              ].map(({ label, value, swatch }) => (
                <li key={label} className="flex items-center gap-2">
                  <span
                    className={`size-2.5 rounded-sm ${swatch}`}
                    aria-hidden
                  />
                  <span className="text-muted-foreground">{label}</span>
                  <span className="font-mono tabular-nums">
                    {formatTokens(value)}
                  </span>
                </li>
              ))}
            </ul>
          </div>
          {renderChart()}
        </>
      )}
    </SoftPanel>
  )
}

function Figure({
  label,
  value,
  detail,
}: {
  label: string
  value: string
  detail: string
}) {
  return (
    <div>
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className="font-mono text-xl font-semibold tabular-nums">{value}</p>
      <p className="text-xs text-muted-foreground tabular-nums">{detail}</p>
    </div>
  )
}
