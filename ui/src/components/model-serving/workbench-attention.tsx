import { useState } from 'react'
import {
  IconAlertCircleFilled,
  IconAlertTriangle,
  IconChevronRight,
  IconCircleCheckFilled,
} from '@tabler/icons-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'

import { useAlertRules } from '@/lib/api/alerts'
import {
  useCallerQuotas,
  useGatewayStatus,
  type ModelCaller,
} from '@/lib/api/model-gateway'
import {
  useModelServingStatus,
  type GPUNode,
  type InferenceService,
} from '@/lib/api/model-serving'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'

import type { ServiceHealth } from './service-health'
import {
  attentionItems,
  type AttentionItem,
  type AttentionSource,
} from './workbench-attention-items'

const COLLAPSED_ITEMS = 6

interface WorkbenchAttentionProps {
  services: InferenceService[]
  health: Map<string, ServiceHealth>
  gpuNodes: GPUNode[]
  callers: ModelCaller[]
  nearLimitCallers: ModelCaller[]
  // Whether any of the above is still loading for the first time.
  loading: boolean
  // What of the above failed to load, so its checks did not run.
  failedSources: AttentionSource[]
}

// Shows what is wrong with model serving right now.
export function WorkbenchAttention({
  services,
  health,
  gpuNodes,
  callers,
  nearLimitCallers,
  loading,
  failedSources,
}: WorkbenchAttentionProps) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState(false)
  const { data: status } = useModelServingStatus()
  const { data: gateway, isLoading: gatewayLoading } = useGatewayStatus()
  const { data: quotas } = useCallerQuotas()
  const alerts = useAlertRules()

  const text = (key: string, values?: Record<string, unknown>) =>
    t(`modelServing.workbench.attention.${key}`, values)

  const sorted = attentionItems(
    {
      services,
      health,
      gpuNodes,
      callers,
      nearLimitCallers,
      status,
      gateway,
      quotas,
      alerts: alerts.data,
      alertsFailed: !!alerts.error,
      failedSources,
    },
    (key, values) => t(key, values)
  )
  const pending = loading || gatewayLoading || alerts.isLoading

  // The band takes the colour of the most severe item, so how bad things are
  // reads before any item does.
  const criticalCount = sorted.filter((item) => item.critical).length
  const tone =
    criticalCount > 0
      ? 'bg-[color-mix(in_oklab,var(--destructive)_10%,var(--card))] dark:bg-[color-mix(in_oklab,var(--destructive)_20%,var(--card))]'
      : sorted.length > 0
        ? 'bg-[color-mix(in_oklab,var(--warning)_10%,var(--card))] dark:bg-[color-mix(in_oklab,var(--warning)_15%,var(--card))]'
        : 'bg-card'

  // With nothing wrong the band is one confident line, not an empty box.
  if (sorted.length === 0 && !pending)
    return (
      <section className="flex items-center gap-2 rounded-2xl bg-card px-6 py-4">
        <IconCircleCheckFilled className="size-4 shrink-0 text-success" />
        <h2 className="text-sm font-medium">{text('allGood')}</h2>
      </section>
    )

  const shown = expanded ? sorted : sorted.slice(0, COLLAPSED_ITEMS)

  return (
    <section className={cn('flex flex-col gap-3 rounded-2xl p-6', tone)}>
      <header className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {sorted.length > 0 && (
          <span
            className={cn(
              'font-mono text-3xl leading-none font-semibold tabular-nums',
              criticalCount > 0 ? 'text-destructive' : 'text-warning'
            )}
          >
            {sorted.length}
          </span>
        )}
        <h2 className="text-base font-semibold">{text('title')}</h2>
        {sorted.length > COLLAPSED_ITEMS && (
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto bg-background/60 hover:bg-background"
            aria-expanded={expanded}
            onClick={() => setExpanded(!expanded)}
          >
            {expanded
              ? text('showLess')
              : text('showAll', { count: sorted.length })}
          </Button>
        )}
      </header>
      {sorted.length === 0 ? (
        <Skeleton className="h-5 w-full" />
      ) : (
        <ul className="-mx-2 grid grid-cols-1 gap-x-6 @3xl/main:grid-cols-2 @5xl/main:grid-cols-3">
          {shown.map((item) => (
            <AttentionLink key={item.key} item={item} />
          ))}
        </ul>
      )}
    </section>
  )
}

function AttentionLink({ item }: { item: AttentionItem }) {
  const { t } = useTranslation()
  const Icon = item.critical ? IconAlertCircleFilled : IconAlertTriangle
  return (
    <li className="min-w-0">
      <Link
        to={item.to}
        className="flex items-start gap-2 rounded-md px-2 py-1.5 text-sm hover:bg-background/60"
      >
        <Icon
          className={cn(
            'mt-0.5 size-4 shrink-0',
            item.critical ? 'text-destructive' : 'text-warning'
          )}
          aria-label={t(
            `modelServing.workbench.attention.${item.critical ? 'critical' : 'warning'}`
          )}
        />
        <span className="min-w-0 break-words">{item.text}</span>
        <IconChevronRight
          className="mt-0.5 ml-auto size-4 shrink-0 text-muted-foreground"
          aria-hidden
        />
      </Link>
    </li>
  )
}
