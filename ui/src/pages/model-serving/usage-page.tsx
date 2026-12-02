import { useTranslation } from 'react-i18next'

import { useModelUsage, useModelUsageSeries } from '@/lib/api/model-usage'
import { translateError } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'
import { Section } from '@/components/model-serving/section'
import { UsageTable } from '@/components/model-serving/usage-table'
import { UsageTrend } from '@/components/model-serving/usage-trend'
import { ObservabilityUnavailable } from '@/components/observability/observability-unavailable'
import { TimeWindowControls } from '@/components/observability/time-window-controls'
import { useTimeWindow } from '@/components/observability/use-time-window'

export function UsagePage() {
  const { t } = useTranslation()
  // The window the Workbench opens with, so its usage figures match here.
  // shortcut: a window changed on the Workbench is not carried over, carry
  // it in the link once that mismatch is reported.
  const timeWindow = useTimeWindow('24h')
  const usage = useModelUsage(timeWindow.start, timeWindow.end)
  const usageSeries = useModelUsageSeries(
    timeWindow.start,
    timeWindow.end,
    timeWindow.step
  )
  const renderContent = () => {
    if (usage.isLoading) return <Skeleton className="h-96 w-full" />
    if (usage.error || !usage.data)
      return (
        <p className="text-sm text-destructive">
          {translateError(usage.error, t)}
        </p>
      )
    if (!usage.data.configured)
      return <ObservabilityUnavailable kind="prometheus" />
    return (
      <>
        <UsageTrend usageSeries={usageSeries} step={timeWindow.step} />
        <Section title={t('modelServing.usage.byCaller')}>
          <UsageTable items={usage.data.items} />
        </Section>
      </>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-bold">{t('modelServing.usage.title')}</h1>
        <div className="ml-auto">
          <TimeWindowControls timeWindow={timeWindow} />
        </div>
      </div>
      {renderContent()}
    </div>
  )
}
