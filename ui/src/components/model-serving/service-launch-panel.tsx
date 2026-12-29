import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import type { GPUNode } from '@/lib/api/model-serving'
import { cn } from '@/lib/utils'

import type { ServiceFormValues } from './service-form'
import { gpuFit, gpuPlan, type GPUNodeFit } from './service-gpu-plan'
import { GPUFitNote } from './service-gpu-summary'

const MAX_NODES = 4
// A node with more GPUs than this, as vGPU nodes have, is drawn as one bar.
const MAX_CELLS = 16

const TAKEN = 'bg-foreground/40'
const PLANNED = 'bg-sidebar-ring'
const FREE = 'bg-foreground/12'

interface ServiceLaunchPanelProps {
  values: ServiceFormValues
  // Undefined while loading or after failing.
  nodes: GPUNode[] | undefined
  // The GPU nodes could not be read, so free GPUs are unknown.
  failed?: boolean
  // An edited service already holds its GPUs, so they are left out.
  editing?: boolean
  rows: { label: string; value: string }[]
  // The form's actions.
  children: ReactNode
}

// ServiceLaunchPanel stays in view next to the form with what the service
// takes and the actions. On a narrow page it is a bar under the form, without
// the nodes and the summary.
export function ServiceLaunchPanel({
  values,
  nodes,
  failed = false,
  editing = false,
  rows,
  children,
}: ServiceLaunchPanelProps) {
  const { t } = useTranslation()
  const plan = gpuPlan(values)
  const fit = nodes ? gpuFit(values, nodes) : undefined

  return (
    <aside className="sticky bottom-0 z-10 rounded-2xl bg-sidebar @4xl/service-layout:top-[calc(var(--header-height)+1rem)] @4xl/service-layout:bottom-auto @4xl/service-layout:self-start dark:bg-sidebar-accent">
      {/* Dark in both themes, so everything inside takes the dark tokens. */}
      <div className="dark flex flex-wrap items-center justify-between gap-x-6 gap-y-3 px-6 py-4 text-foreground @4xl/service-layout:max-h-[calc(100dvh-var(--header-height)-3rem)] @4xl/service-layout:flex-col @4xl/service-layout:flex-nowrap @4xl/service-layout:items-stretch @4xl/service-layout:justify-start @4xl/service-layout:gap-6 @4xl/service-layout:py-6">
        {!editing && (
          <div className="min-w-0">
            <p className="text-sm text-muted-foreground">
              {values.gpuType === 'vgpu'
                ? t('modelServing.services.gpuSummary.vgpuTotal')
                : t('modelServing.services.gpuSummary.total')}
            </p>
            <p className="flex items-baseline gap-3">
              <span className="font-mono text-3xl font-semibold tabular-nums @4xl/service-layout:text-6xl">
                {plan ? plan.total : '—'}
              </span>
              {plan && (
                <span className="text-sm text-muted-foreground">
                  {t('modelServing.services.gpuSummary.pods', {
                    count: plan.pods,
                  })}
                </span>
              )}
            </p>
            <p className="mt-1 text-sm" aria-live="polite">
              <GPUFitNote plan={plan} fit={fit} failed={failed} />
            </p>
          </div>
        )}
        <div className="hidden min-h-0 space-y-6 overflow-y-auto @4xl/service-layout:block">
          {!editing && fit && fit.nodes.length > 0 && (
            <NodeMap nodes={fit.nodes} />
          )}
          <dl className="space-y-2 text-sm">
            {rows.map(({ label, value }) => (
              <div key={label} className="flex justify-between gap-4">
                <dt className="shrink-0 text-muted-foreground">{label}</dt>
                <dd className="min-w-0 truncate font-medium" title={value}>
                  {value}
                </dd>
              </div>
            ))}
          </dl>
        </div>
        {children}
      </div>
    </aside>
  )
}

function NodeMap({ nodes }: { nodes: GPUNodeFit[] }) {
  const { t } = useTranslation()
  const shown = [...nodes]
    .sort((a, b) => b.planned - a.planned)
    .slice(0, MAX_NODES)
  const hidden = nodes.length - shown.length

  return (
    <div className="space-y-4">
      {shown.map((node) => (
        <NodeUse key={node.name} node={node} />
      ))}
      {hidden > 0 && (
        <p className="text-xs text-muted-foreground">
          {t('modelServing.services.gpuSummary.moreNodes', { count: hidden })}
        </p>
      )}
      <div className="space-y-1.5 text-xs text-muted-foreground">
        <ul className="flex flex-wrap gap-x-4 gap-y-1">
          {(
            [
              ['taken', TAKEN],
              ['planned', PLANNED],
              ['available', FREE],
            ] as const
          ).map(([key, color]) => (
            <li key={key} className="flex items-center gap-1.5">
              <span className={cn('size-2.5 rounded-sm', color)} aria-hidden />
              {t(`modelServing.services.gpuSummary.${key}`)}
            </li>
          ))}
        </ul>
        <p>{t('modelServing.services.gpuSummary.estimate')}</p>
      </div>
    </div>
  )
}

function NodeUse({ node }: { node: GPUNodeFit }) {
  const { t } = useTranslation()
  const { name, product, allocatable, planned } = node
  // More can be allocated than a node still offers, after a GPU failed.
  const allocated = Math.min(node.allocated, allocatable)
  const free = allocatable - allocated - planned
  const parts = [
    { key: 'taken', count: allocated, color: TAKEN },
    { key: 'planned', count: planned, color: PLANNED },
    { key: 'free', count: free, color: FREE },
  ]
  const label = t('modelServing.services.gpuSummary.nodeUse', {
    node: name,
    allocated,
    planned,
    free,
  })

  return (
    <div className="space-y-1.5">
      <div className="flex items-baseline justify-between gap-3 text-xs">
        <p className="min-w-0 truncate" title={name}>
          <span className="font-semibold">{name}</span>
          {product && (
            <span className="ml-2 text-muted-foreground">{product}</span>
          )}
        </p>
        <p className="shrink-0 font-mono tabular-nums">
          {allocated + planned} / {allocatable}
        </p>
      </div>
      {allocatable > MAX_CELLS ? (
        <div role="img" aria-label={label} className="flex h-3 gap-0.5">
          {parts.map(({ key, count, color }) => (
            <span
              key={key}
              className={cn('rounded-sm', color, count === 0 && 'hidden')}
              style={{ flexGrow: count }}
            />
          ))}
        </div>
      ) : (
        <div role="img" aria-label={label} className="flex flex-wrap gap-1.5">
          {parts.flatMap(({ key, count, color }) =>
            Array.from({ length: count }, (_, index) => (
              <span
                key={`${key}-${index}`}
                className={cn('size-6 rounded-md', color)}
              />
            ))
          )}
        </div>
      )}
    </div>
  )
}
