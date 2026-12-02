import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import type { useModelUsageSeries } from '@/lib/api/model-usage'
import { translateError } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'
import { formatValue, TimeSeries } from '@/components/observability/time-series'
import { TimeSeriesChart } from '@/components/observability/time-series-chart'

import { Section } from './section'

const SECONDS_PER_MINUTE = 60
const CHART_HEIGHT = 240

interface UsageTrendProps {
  usageSeries: Pick<
    ReturnType<typeof useModelUsageSeries>,
    'data' | 'isLoading' | 'error'
  >
  // The seconds each point of the series covers.
  step: number
  // Shown in place of the chart when usage cannot be read at all.
  fallback?: ReactNode
}

// The tokens each caller used over time, one line per caller.
export function UsageTrend({ usageSeries, step, fallback }: UsageTrendProps) {
  const { t } = useTranslation()
  const series = useMemo<TimeSeries[]>(
    () =>
      (usageSeries.data?.series ?? []).map((item, index) => ({
        key: `s${index}`,
        label: item.caller,
        metric: { caller: item.caller },
        points: item.points.map(
          ([time, tokens]) => [time * 1000, tokens] as [number, number]
        ),
      })),
    [usageSeries.data]
  )

  const renderChart = () => {
    if (usageSeries.isLoading)
      return <Skeleton className="w-full" style={{ height: CHART_HEIGHT }} />
    const message = usageSeries.error
      ? translateError(usageSeries.error, t)
      : series.length === 0
        ? t('modelServing.usage.empty')
        : undefined
    if (message)
      return (
        <p
          className={`flex items-center justify-center text-center text-sm ${usageSeries.error ? 'text-destructive' : 'text-muted-foreground'}`}
          style={{ height: CHART_HEIGHT }}
        >
          {message}
        </p>
      )
    return (
      <TimeSeriesChart
        series={series}
        formatValue={formatValue}
        height={CHART_HEIGHT}
      />
    )
  }

  return (
    <Section
      title={t('modelServing.usage.trend')}
      hint={
        step < SECONDS_PER_MINUTE
          ? t('modelServing.usage.trendHintSeconds', { seconds: step })
          : t('modelServing.usage.trendHint', {
              minutes: step / SECONDS_PER_MINUTE,
            })
      }
    >
      {fallback ?? renderChart()}
    </Section>
  )
}
