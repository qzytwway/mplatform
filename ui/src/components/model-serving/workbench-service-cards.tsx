import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'

import {
  useServiceOptions,
  type InferenceService,
} from '@/lib/api/model-serving'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

import { formatGPUSpec } from './gpu-spec'
import {
  formatMs,
  formatPercent,
  healthIssues,
  SERVICE_STATUS_ORDER,
  serviceKey,
  serviceStatus,
  type ServiceHealth,
  type ServiceThroughput,
} from './service-health'
import { engineLabel } from './service-modes'
import { ServiceStatusBadge } from './service-status-badge'
import { ThroughputSparkline } from './throughput-sparkline'

const COLLAPSED_SERVICES = 10

interface Period {
  start: number
  end: number
  step: number
}

interface WorkbenchServiceCardsProps extends Period {
  services: InferenceService[]
  health: Map<string, ServiceHealth>
  // Undefined while it loads.
  throughput: ServiceThroughput | undefined
}

// Shows how every service is doing, the ones that need attention first.
export function WorkbenchServiceCards({
  services,
  health,
  throughput,
  ...period
}: WorkbenchServiceCardsProps) {
  const { t } = useTranslation()
  const { data: options } = useServiceOptions()
  const [expanded, setExpanded] = useState(false)

  const statusOrder = (service: InferenceService) =>
    SERVICE_STATUS_ORDER[
      serviceStatus(
        service,
        health.get(serviceKey(service.namespace, service.name))
      )
    ]
  const sorted = [...services].sort((a, b) => statusOrder(a) - statusOrder(b))
  const shown = expanded ? sorted : sorted.slice(0, COLLAPSED_SERVICES)

  return (
    <div className="flex flex-col gap-4">
      <ul className="grid grid-cols-[repeat(auto-fill,minmax(13rem,1fr))] gap-4">
        {shown.map((service) => {
          const key = serviceKey(service.namespace, service.name)
          return (
            <ServiceCard
              key={key}
              service={service}
              engine={engineLabel(options?.engines, service.runtime)}
              metrics={health.get(key)}
              points={throughput && (throughput.get(key) ?? [])}
              period={period}
            />
          )
        })}
      </ul>
      {sorted.length > COLLAPSED_SERVICES && (
        <Button
          variant="ghost"
          size="sm"
          className="self-center"
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded
            ? t('modelServing.workbench.attention.showLess')
            : t('modelServing.workbench.showAllServices', {
                count: sorted.length,
              })}
        </Button>
      )}
    </div>
  )
}

interface ServiceCardProps {
  service: InferenceService
  engine: string
  metrics: ServiceHealth | undefined
  points: [number, number][] | undefined
  period: Period
}

function ServiceCard({
  service,
  engine,
  metrics,
  points,
  period,
}: ServiceCardProps) {
  const { t } = useTranslation()
  const text = (key: string, values?: Record<string, unknown>) =>
    t(`modelServing.workbench.${key}`, values)

  const status = serviceStatus(service, metrics)
  const issues = healthIssues(metrics)
  const warn = (issue: boolean) => (issue ? 'font-medium text-warning' : '')
  const kvCacheRatio = metrics?.kvCacheRatio

  const renderTrend = () => {
    if (!points) return null
    if (points.length > 0)
      return (
        <ThroughputSparkline
          points={points}
          {...period}
          label={text('throughputTrend', {
            name: service.name,
            max: formatRate(Math.max(...points.map(([, value]) => value))),
          })}
        />
      )
    return (
      <p className="text-xs text-muted-foreground">
        {status === 'notReady'
          ? text('replicasReady', {
              ready: service.roles.reduce(
                (sum, role) => sum + role.readyReplicas,
                0
              ),
              replicas: service.roles.reduce(
                (sum, role) => sum + role.replicas,
                0
              ),
            })
          : text('noTrend')}
      </p>
    )
  }

  return (
    <li
      data-soft-panel
      className="relative flex min-w-0 flex-col gap-3 rounded-2xl bg-card p-5 hover:bg-[color-mix(in_oklab,var(--muted)_40%,var(--card))]"
    >
      <div className="flex items-center justify-between gap-2">
        <ServiceStatusBadge status={status} />
        <span className="truncate text-xs text-muted-foreground">{engine}</span>
      </div>
      <div className="min-w-0">
        {/* The link covers the card, so all of it opens the service. */}
        <Link
          to={MODEL_SERVING_PATHS.service(service.namespace, service.name)}
          className="block font-semibold break-words outline-none after:absolute after:inset-0 after:rounded-2xl focus-visible:after:ring-[3px] focus-visible:after:ring-ring/50"
        >
          {service.name}
        </Link>
        <p
          className="truncate text-xs text-muted-foreground"
          title={service.model}
        >
          {service.model}
        </p>
      </div>
      <div>
        <p className="font-mono text-2xl leading-tight font-semibold tabular-nums">
          {metrics?.tokensPerSecond === undefined
            ? '-'
            : formatRate(metrics.tokensPerSecond)}
        </p>
        <p className="text-xs text-muted-foreground">
          {text('tokensPerSecond')}
        </p>
      </div>
      <div className="flex h-12 flex-col justify-end">{renderTrend()}</div>
      <dl className="flex flex-col gap-1.5 text-xs">
        <Row label={text('kvCache')}>
          <span className={warn(issues.kvCache)}>
            {kvCacheRatio === undefined ? '-' : formatPercent(kvCacheRatio)}
          </span>
        </Row>
        <div
          aria-hidden
          className="mb-1 h-1.5 overflow-hidden rounded-full bg-muted"
        >
          <div
            className={cn(
              'h-full rounded-full',
              issues.kvCache ? 'bg-warning' : 'bg-chart-1'
            )}
            style={{ width: `${Math.min(kvCacheRatio ?? 0, 1) * 100}%` }}
          />
        </div>
        <Row label={text('firstToken')}>
          <span className={warn(issues.firstToken)}>
            {Number.isFinite(metrics?.firstTokenSeconds)
              ? formatMs(metrics!.firstTokenSeconds! * 1000)
              : '-'}
          </span>
        </Row>
        <Row label={text('runningQueued')}>
          {metrics?.running === undefined && metrics?.queued === undefined ? (
            '-'
          ) : (
            <>
              {metrics.running ?? 0} /{' '}
              <span className={warn(issues.queued)}>{metrics.queued ?? 0}</span>
            </>
          )}
        </Row>
        <Row label={t('common.fields.ready')}>
          {service.roles.map((role) => (
            <span
              key={role.name}
              className={cn(
                'block',
                !role.ready && !service.stopped && 'text-destructive'
              )}
            >
              {service.roles.length > 1 &&
                `${t(`modelServing.roles.${role.name}`, { defaultValue: role.name })} `}
              {`${role.readyReplicas}/${role.replicas}`}
            </span>
          ))}
        </Row>
        <Row label={t('modelServing.services.gpuCount')}>
          {formatGPUSpec(service, t)}
        </Row>
        <Row label={t('modelServing.services.published')}>
          {service.published ? t('common.values.yes') : '-'}
        </Row>
      </dl>
    </li>
  )
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-3">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-right font-mono break-words tabular-nums">
        {children}
      </dd>
    </div>
  )
}

function formatRate(value: number) {
  return value.toLocaleString(undefined, {
    maximumFractionDigits: value < 10 ? 1 : 0,
  })
}
