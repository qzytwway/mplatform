import { useMemo } from 'react'
import { IconPlus } from '@tabler/icons-react'
import { useTranslation } from 'react-i18next'
import { useNavigate } from 'react-router-dom'

import { useModelCallers } from '@/lib/api/model-gateway'
import {
  useGPUNodes,
  useInferenceServices,
  useModelServingStatus,
} from '@/lib/api/model-serving'
import { useModelUsage, useModelUsageSeries } from '@/lib/api/model-usage'
import { usePrometheusQuery } from '@/lib/api/prometheus'
import { ENGINE_METRICS } from '@/lib/engine-metrics'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { EmptyState } from '@/components/model-serving/empty-state'
import {
  serviceKey,
  serviceStatus,
  useServiceHealth,
  useServiceThroughput,
  type ServiceHealth,
  type ServiceStatus,
  type ServiceThroughput,
} from '@/components/model-serving/service-health'
import { SoftHeader, SoftPanel } from '@/components/model-serving/soft-panel'
import { WorkbenchAttention } from '@/components/model-serving/workbench-attention'
import { WorkbenchGPUNodes } from '@/components/model-serving/workbench-gpu-nodes'
import { WorkbenchServiceCards } from '@/components/model-serving/workbench-service-cards'
import { WorkbenchUsagePanel } from '@/components/model-serving/workbench-usage-panel'
import { ObservabilityUnavailable } from '@/components/observability/observability-unavailable'
import { TimeWindowControls } from '@/components/observability/time-window-controls'
import { useTimeWindow } from '@/components/observability/use-time-window'

const SECONDS_PER_MINUTE = 60
// The current rate per caller is the last minute of this window, which is
// wide enough for the usage series to measure a rate.
const CURRENT_RATE_WINDOW_SECONDS = 5 * SECONDS_PER_MINUTE
const TOP_MODELS = 5
const NEAR_LIMIT_RATIO = 0.9
const NO_THROUGHPUT: ServiceThroughput = new Map()

// The 95th percentile time to first token across the platform's services.
// Prefill pods of PD services never return the first token to the client.
function ttftQuery(seconds: number) {
  return `histogram_quantile(0.95, sum by (le) (rate({__name__=~"${ENGINE_METRICS.firstTokenBuckets}", inference_service!="", inference_role!="prefill"}[${seconds}s])))`
}

export function WorkbenchPage() {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const timeWindow = useTimeWindow('24h')
  const services = useInferenceServices()
  const { data: status } = useModelServingStatus()
  const gpus = useGPUNodes()
  const callers = useModelCallers()
  const usage = useModelUsage(timeWindow.start, timeWindow.end)
  const usageSeries = useModelUsageSeries(
    timeWindow.start,
    timeWindow.end,
    timeWindow.step
  )
  const currentUsage = useModelUsageSeries(
    timeWindow.end - CURRENT_RATE_WINDOW_SECONDS,
    timeWindow.end,
    SECONDS_PER_MINUTE
  )
  const prometheusConfigured = usage.data?.configured === true
  const ttft = usePrometheusQuery(
    ttftQuery(timeWindow.end - timeWindow.start),
    { time: timeWindow.end, enabled: prometheusConfigured }
  )
  const healthQuery = useServiceHealth(timeWindow.end)
  const health = useMemo(
    () => healthQuery.data ?? new Map<string, ServiceHealth>(),
    [healthQuery.data]
  )
  const throughput = useServiceThroughput(
    timeWindow.start,
    timeWindow.end,
    timeWindow.step
  )

  const compact = useMemo(
    () =>
      new Intl.NumberFormat(i18n.language, {
        notation: 'compact',
        maximumFractionDigits: 1,
      }),
    [i18n.language]
  )

  const serviceItems = services.data?.items ?? []
  const readyServices = serviceItems.filter((service) => service.ready).length
  const statusCounts = serviceItems.reduce<Record<ServiceStatus, number>>(
    (counts, service) => {
      const status = serviceStatus(
        service,
        health.get(serviceKey(service.namespace, service.name))
      )
      return { ...counts, [status]: counts[status] + 1 }
    },
    { notReady: 0, attention: 0, ok: 0, stopped: 0 }
  )

  const usageItems = useMemo(() => usage.data?.items ?? [], [usage.data])
  const modelRanking = useMemo(() => {
    const tokens = new Map<string, number>()
    for (const item of usageItems)
      tokens.set(
        item.model,
        (tokens.get(item.model) ?? 0) + item.inputTokens + item.outputTokens
      )
    return [...tokens.entries()]
      .map(([model, total]) => ({ model, total }))
      .sort((a, b) => b.total - a.total)
      .slice(0, TOP_MODELS)
  }, [usageItems])
  const topModelTokens = modelRanking[0]?.total ?? 0

  const currentRate = useMemo(
    () =>
      new Map(
        (currentUsage.data?.series ?? []).map((item) => [
          item.caller,
          item.points.at(-1)?.[1] ?? 0,
        ])
      ),
    [currentUsage.data]
  )

  const ttftSample =
    ttft.data?.resultType === 'vector'
      ? ttft.data.result[0]?.value?.[1]
      : undefined
  const ttftSeconds = ttftSample === undefined ? NaN : Number(ttftSample)

  const callerUsage = (callers.data?.items ?? []).map((caller) => {
    const rate = currentRate.get(caller.name) ?? 0
    const ratio = caller.tokensPerMinute
      ? Math.min(rate / caller.tokensPerMinute, 1)
      : 0
    return {
      caller,
      rate,
      ratio,
      nearLimit: caller.enabled && ratio >= NEAR_LIMIT_RATIO,
    }
  })
  const nearLimitCallers = callerUsage
    .filter((usage) => usage.nearLimit)
    .map((usage) => usage.caller)

  const unavailable = usage.data && !prometheusConfigured

  // What stands in for the usage while it cannot be read.
  const usageFallback = usage.isLoading ? (
    <Skeleton className="h-80 w-full" />
  ) : usage.error ? (
    <p className="text-sm text-destructive">{translateError(usage.error, t)}</p>
  ) : unavailable ? (
    <ObservabilityUnavailable kind="prometheus" className="border-0" />
  ) : undefined

  const renderServices = () => {
    if (serviceItems.length > 0)
      return (
        <WorkbenchServiceCards
          services={serviceItems}
          health={health}
          throughput={
            throughput.isLoading
              ? undefined
              : (throughput.data ?? NO_THROUGHPUT)
          }
          start={timeWindow.start}
          end={timeWindow.end}
          step={timeWindow.step}
        />
      )
    return (
      <div className="rounded-2xl bg-card p-6">
        {services.isLoading ? (
          <Skeleton className="h-48 w-full" />
        ) : services.error ? (
          <p className="text-sm text-destructive">
            {translateError(services.error, t)}
          </p>
        ) : (
          <EmptyState
            title={t('modelServing.services.empty')}
            hint={t('modelServing.services.emptyHint')}
          />
        )}
      </div>
    )
  }

  const renderCallers = () => {
    if (callers.isLoading) return <Skeleton className="h-48 w-full" />
    if (callers.error)
      return (
        <p className="text-sm text-destructive">
          {translateError(callers.error, t)}
        </p>
      )
    if (callerUsage.length === 0)
      return <EmptyState title={t('modelServing.callers.empty')} />
    return (
      <ul className="flex flex-col gap-4">
        {callerUsage.map(({ caller, rate, ratio, nearLimit }) => {
          const limit = caller.tokensPerMinute
          return (
            <li key={caller.id}>
              <div className="flex items-baseline justify-between gap-3 text-sm">
                <span className="flex min-w-0 items-center gap-2">
                  <span className="truncate font-medium">{caller.name}</span>
                  {!caller.enabled && (
                    <Badge variant="secondary">
                      {t('modelServing.workbench.disabled')}
                    </Badge>
                  )}
                  {nearLimit && (
                    <Badge
                      variant="outline"
                      className="border-warning/40 text-warning"
                    >
                      {t('modelServing.workbench.nearLimit')}
                    </Badge>
                  )}
                </span>
                <span className="shrink-0 font-mono text-xs text-muted-foreground tabular-nums">
                  {limit
                    ? `${compact.format(rate)} / ${compact.format(limit)}`
                    : `${compact.format(rate)} · ${t('modelServing.callers.unlimited')}`}
                </span>
              </div>
              <div className="mt-1.5 h-2 overflow-hidden rounded-full bg-muted">
                <div
                  className={`h-full rounded-full ${nearLimit ? 'bg-warning' : 'bg-chart-1'}`}
                  style={{ width: `${ratio * 100}%` }}
                />
              </div>
            </li>
          )
        })}
      </ul>
    )
  }

  const renderRanking = () => {
    if (usage.isLoading) return <Skeleton className="h-48 w-full" />
    if (usage.error)
      return (
        <p className="text-sm text-destructive">
          {translateError(usage.error, t)}
        </p>
      )
    if (modelRanking.length === 0)
      return (
        <EmptyState
          title={
            unavailable
              ? t('modelServing.workbench.noData')
              : t('modelServing.usage.empty')
          }
        />
      )
    return (
      <ul className="flex flex-col gap-4">
        {modelRanking.map(({ model, total }) => (
          <li key={model} className="text-sm">
            <div className="flex items-baseline justify-between gap-3">
              <span className="truncate" title={model}>
                {model}
              </span>
              <span className="shrink-0 font-mono tabular-nums">
                {compact.format(total)}
              </span>
            </div>
            <div className="mt-1.5 h-2 overflow-hidden rounded-full bg-muted">
              <div
                className="h-full rounded-full bg-chart-1"
                style={{ width: `${(total / topModelTokens) * 100}%` }}
              />
            </div>
          </li>
        ))}
      </ul>
    )
  }

  return (
    <div data-soft-ground className="flex flex-col gap-6">
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-bold">
          {t('modelServing.workbench.title')}
        </h1>
        <div className="ml-auto flex flex-wrap items-center gap-2">
          <TimeWindowControls timeWindow={timeWindow} />
          <Button
            variant="outline"
            onClick={() => navigate(MODEL_SERVING_PATHS.modelCreate)}
          >
            {t('modelServing.models.create')}
          </Button>
          <Button
            variant="outline"
            onClick={() => navigate(MODEL_SERVING_PATHS.callerCreate)}
          >
            {t('modelServing.callers.create')}
          </Button>
          <Button
            onClick={() => navigate(MODEL_SERVING_PATHS.serviceCreate)}
            disabled={status?.lws === false}
          >
            <IconPlus className="mr-2 h-4 w-4" />
            {t('modelServing.services.create')}
          </Button>
        </div>
      </div>

      <WorkbenchAttention
        services={serviceItems}
        health={health}
        gpuNodes={gpus.data?.items ?? []}
        callers={callers.data?.items ?? []}
        nearLimitCallers={nearLimitCallers}
        loading={
          services.isLoading ||
          gpus.isLoading ||
          callers.isLoading ||
          healthQuery.isLoading
        }
        failedSources={[
          {
            failed: !!services.error,
            name: t('nav.inferenceServices'),
            to: MODEL_SERVING_PATHS.services,
          },
          {
            failed: !!(healthQuery.error || throughput.error),
            name: t('modelServing.workbench.attention.metrics'),
            to: '/observability/metrics',
          },
          {
            failed: !!gpus.error,
            name: t('nav.gpuResources'),
            to: MODEL_SERVING_PATHS.gpus,
          },
          {
            failed: !!callers.error,
            name: t('nav.gateway'),
            to: MODEL_SERVING_PATHS.gateway,
          },
        ].filter((source) => source.failed)}
      />

      <div className="grid grid-cols-1 gap-6 @5xl/main:grid-cols-[minmax(0,1fr)_21rem]">
        <WorkbenchUsagePanel
          items={usageItems}
          firstTokenSeconds={
            Number.isFinite(ttftSeconds) ? ttftSeconds : undefined
          }
          series={usageSeries}
          step={timeWindow.step}
          formatTokens={compact.format}
          fallback={usageFallback}
        />
        <WorkbenchGPUNodes
          nodes={gpus.data?.items ?? []}
          loading={gpus.isLoading}
          error={gpus.error}
        />
      </div>

      <section className="flex min-w-0 flex-col gap-4">
        <SoftHeader
          title={t('nav.inferenceServices')}
          hint={
            serviceItems.length > 0
              ? t('modelServing.workbench.servicesSummary', {
                  total: serviceItems.length,
                  ready: readyServices,
                  notReady: statusCounts.notReady,
                  attention: statusCounts.attention,
                })
              : undefined
          }
          link={{
            to: MODEL_SERVING_PATHS.services,
            label: t('modelServing.workbench.viewServices'),
          }}
        />
        {renderServices()}
      </section>

      <div className="grid grid-cols-1 gap-6 @3xl/main:grid-cols-2">
        <SoftPanel
          title={t('modelServing.workbench.modelRanking')}
          link={{
            to: MODEL_SERVING_PATHS.usage,
            label: t('modelServing.workbench.viewUsage'),
          }}
        >
          {renderRanking()}
        </SoftPanel>
        <SoftPanel
          title={t('modelServing.workbench.callerLimits')}
          hint={t('modelServing.workbench.callerLimitsHint')}
          link={{
            to: MODEL_SERVING_PATHS.gateway,
            label: t('modelServing.workbench.viewGateway'),
          }}
        >
          {renderCallers()}
        </SoftPanel>
      </div>
    </div>
  )
}
