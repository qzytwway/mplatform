import { useQuery } from '@tanstack/react-query'

import type { InferenceService } from '@/lib/api/model-serving'
import { queryPrometheus, queryPrometheusRange } from '@/lib/api/prometheus'
import { ENGINE_METRICS } from '@/lib/engine-metrics'
import { useCluster } from '@/hooks/use-cluster'

// What the workbench reports as a problem.
export const KV_CACHE_WARN_RATIO = 0.9
export const QUEUED_WARN_REQUESTS = 5
export const FIRST_TOKEN_WARN_SECONDS = 1

export interface ServiceHealth {
  tokensPerSecond?: number
  firstTokenSeconds?: number
  running?: number
  queued?: number
  kvCacheRatio?: number
}

const RATE_WINDOW_SECONDS = 300
const BY_SERVICE = 'by (namespace, inference_service)'

// Only the pods of the platform's services carry inference_service.
function series(names: string, role = '') {
  return `{__name__=~"${names}", inference_service!=""${role}}`
}

// The input and the output tokens per second. Prefill pods of PD services do
// not generate tokens, and their decode pods count the prompt a second time.
// They are queried apart and added up, as some services report only one.
function tokenQueries(windowSeconds: number) {
  return [
    series(ENGINE_METRICS.promptTokens, ', inference_role!="decode"'),
    series(ENGINE_METRICS.generationTokens, ', inference_role!="prefill"'),
  ].map((tokens) => `sum ${BY_SERVICE} (rate(${tokens}[${windowSeconds}s]))`)
}

// Prefill pods of PD services do not return the first token. Fields queried
// more than once are added up.
const QUERIES: [keyof ServiceHealth, string][] = [
  ...tokenQueries(RATE_WINDOW_SECONDS).map(
    (query): [keyof ServiceHealth, string] => ['tokensPerSecond', query]
  ),
  [
    'firstTokenSeconds',
    `histogram_quantile(0.95, sum by (le, namespace, inference_service) (rate(${series(ENGINE_METRICS.firstTokenBuckets, ', inference_role!="prefill"')}[${RATE_WINDOW_SECONDS}s])))`,
  ],
  ['running', `sum ${BY_SERVICE} (${series(ENGINE_METRICS.runningRequests)})`],
  ['queued', `sum ${BY_SERVICE} (${series(ENGINE_METRICS.queuedRequests)})`],
  [
    'kvCacheRatio',
    `max ${BY_SERVICE} (${series(ENGINE_METRICS.kvCacheUsage)})`,
  ],
]

export function serviceKey(namespace: string, name: string) {
  return `${namespace}/${name}`
}

// The current inference metrics of every service, keyed by serviceKey. They
// are one query: useQueries would start over with every new time and drop
// the last result while the next one loads.
export function useServiceHealth(time: number) {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: ['service-health', currentCluster, time],
    queryFn: async ({ signal }) => {
      const results = await Promise.all(
        QUERIES.map(([, query]) =>
          queryPrometheus(query, { cluster: currentCluster!, time, signal })
        )
      )
      const health = new Map<string, ServiceHealth>()
      results.forEach((result, index) => {
        if (result.resultType !== 'vector') return
        const field = QUERIES[index][0]
        for (const { metric, value } of result.result) {
          if (!value) continue
          const key = serviceKey(metric.namespace, metric.inference_service)
          const current = health.get(key) ?? {}
          health.set(key, {
            ...current,
            [field]: (current[field] ?? 0) + Number(value[1]),
          })
        }
      })
      return health
    },
    enabled: !!currentCluster,
    retry: false,
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[1] === currentCluster ? previous : undefined,
  })
}

// Tokens per second over time as [seconds, value], keyed by serviceKey.
export type ServiceThroughput = Map<string, [number, number][]>

// How the throughput of every service moved over a period.
export function useServiceThroughput(start: number, end: number, step: number) {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: ['service-throughput', currentCluster, step, start, end],
    queryFn: async ({ signal }): Promise<ServiceThroughput> => {
      // A window shorter than the step would miss what happens in between.
      const results = await Promise.all(
        tokenQueries(Math.max(step, RATE_WINDOW_SECONDS)).map((query) =>
          queryPrometheusRange(query, {
            cluster: currentCluster!,
            start,
            end,
            step,
            signal,
          })
        )
      )
      const totals = new Map<string, Map<number, number>>()
      for (const result of results) {
        if (result.resultType !== 'matrix') continue
        for (const { metric, values = [] } of result.result) {
          const key = serviceKey(metric.namespace, metric.inference_service)
          const byTime = totals.get(key) ?? new Map<number, number>()
          for (const [time, value] of values)
            byTime.set(time, (byTime.get(time) ?? 0) + Number(value))
          totals.set(key, byTime)
        }
      }
      return new Map(
        [...totals].map(([key, byTime]) => [
          key,
          [...byTime].sort(([a], [b]) => a - b),
        ])
      )
    },
    enabled: !!currentCluster,
    retry: false,
    // Another step means another period, which the old points do not fit.
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[1] === currentCluster &&
      previousQuery?.queryKey[2] === step
        ? previous
        : undefined,
  })
}

export function healthIssues(health: ServiceHealth | undefined) {
  return {
    kvCache: (health?.kvCacheRatio ?? 0) >= KV_CACHE_WARN_RATIO,
    queued: (health?.queued ?? 0) >= QUEUED_WARN_REQUESTS,
    firstToken: (health?.firstTokenSeconds ?? 0) >= FIRST_TOKEN_WARN_SECONDS,
  }
}

export type ServiceStatus = 'notReady' | 'attention' | 'ok' | 'stopped'

// Where a service stands on the workbench: not ready is worse than running
// with a health issue. A stopped service is down on purpose, not failing.
export function serviceStatus(
  service: Pick<InferenceService, 'ready' | 'stopped'>,
  health: ServiceHealth | undefined
): ServiceStatus {
  if (service.stopped) return 'stopped'
  if (!service.ready) return 'notReady'
  return Object.values(healthIssues(health)).some(Boolean) ? 'attention' : 'ok'
}

// The worst status first.
export const SERVICE_STATUS_ORDER: Record<ServiceStatus, number> = {
  notReady: 0,
  attention: 1,
  ok: 2,
  stopped: 3,
}

export function formatMs(ms: number) {
  return `${Math.round(ms).toLocaleString()} ms`
}

export function formatPercent(ratio: number) {
  return `${Math.round(ratio * 100)}%`
}
