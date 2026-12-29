import { useTranslation } from 'react-i18next'

import type { GPUNode } from '@/lib/api/model-serving'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { Skeleton } from '@/components/ui/skeleton'

import { EmptyState } from './empty-state'
import { GPUCells } from './gpu-cells'
import { SoftPanel } from './soft-panel'

interface WorkbenchGPUNodesProps {
  nodes: GPUNode[]
  loading: boolean
  error: unknown
}

// How a node's GPUs, or vGPUs following its mode, stand. The ones nobody holds
// are out of reach when the node is not ready or no longer offers them.
function nodeUse(node: GPUNode) {
  const idle = Math.max(node.capacity - node.allocated, 0)
  const free = node.ready
    ? Math.min(Math.max(node.allocatable - node.allocated, 0), idle)
    : 0
  return {
    // More can be allocated than a node still has, after a GPU failed.
    taken: Math.min(node.allocated, node.capacity),
    free,
    unavailable: idle - free,
  }
}

function modeTotals(nodes: GPUNode[], mode: GPUNode['mode']) {
  return nodes
    .filter((node) => node.mode === mode)
    .reduce(
      (totals, node) => ({
        capacity: totals.capacity + node.capacity,
        allocated: totals.allocated + node.allocated,
        unavailable: totals.unavailable + nodeUse(node).unavailable,
      }),
      { capacity: 0, allocated: 0, unavailable: 0 }
    )
}

// Shows how many GPUs are allocated, in all and on each node, the nodes that
// are not ready first.
export function WorkbenchGPUNodes({
  nodes,
  loading,
  error,
}: WorkbenchGPUNodesProps) {
  const { t } = useTranslation()

  const renderContent = () => {
    if (loading) return <Skeleton className="h-60 w-full" />
    if (error)
      return (
        <p className="text-sm text-destructive">{translateError(error, t)}</p>
      )
    if (nodes.length === 0)
      return <EmptyState title={t('modelServing.workbench.noGPUs')} />
    const sorted = [...nodes].sort((a, b) => Number(a.ready) - Number(b.ready))
    return (
      <>
        <Totals nodes={nodes} />
        <ul className="flex max-h-80 flex-col gap-4 overflow-y-auto">
          {sorted.map((node) => (
            <NodeRow key={node.name} node={node} />
          ))}
        </ul>
      </>
    )
  }

  return (
    <SoftPanel
      title={t('nav.gpuResources')}
      link={{
        to: MODEL_SERVING_PATHS.gpus,
        label: t('modelServing.workbench.viewGPUs'),
      }}
    >
      {renderContent()}
    </SoftPanel>
  )
}

// Whole GPUs and vGPUs are counted apart; vGPUs lead only when the cluster has
// no node in whole mode.
function Totals({ nodes }: { nodes: GPUNode[] }) {
  const { t } = useTranslation()
  const whole = modeTotals(nodes, 'whole')
  const vgpu = modeTotals(nodes, 'vgpu')
  const shown = whole.capacity ? whole : vgpu
  const ratio = shown.capacity ? shown.allocated / shown.capacity : 0
  const count = Math.max(shown.capacity - shown.allocated, 0)

  return (
    <div className="flex items-center gap-5">
      <AllocationRing ratio={ratio} />
      <div className="min-w-0">
        <p className="text-xs text-muted-foreground">
          {shown === whole
            ? t('modelServing.workbench.gpuAllocated')
            : t('modelServing.workbench.vgpuOnly')}
        </p>
        <p className="font-mono text-2xl font-semibold tabular-nums">
          {shown.allocated} / {shown.capacity}
        </p>
        <p className="text-xs text-muted-foreground tabular-nums">
          {shown.unavailable > 0
            ? t('modelServing.workbench.gpuIdleUnavailable', {
                count,
                unavailable: shown.unavailable,
              })
            : t('modelServing.workbench.gpuIdle', { count })}
        </p>
        {shown === whole && vgpu.capacity > 0 && (
          <p className="text-xs text-muted-foreground tabular-nums">
            {t('modelServing.workbench.vgpuAllocated', {
              allocated: vgpu.allocated,
              capacity: vgpu.capacity,
            })}
          </p>
        )}
      </div>
    </div>
  )
}

function AllocationRing({ ratio }: { ratio: number }) {
  return (
    <div className="relative size-24 shrink-0">
      <svg viewBox="0 0 96 96" className="size-full -rotate-90" aria-hidden>
        <circle
          cx="48"
          cy="48"
          r="41"
          fill="none"
          strokeWidth="12"
          className="stroke-muted"
        />
        <circle
          cx="48"
          cy="48"
          r="41"
          fill="none"
          strokeWidth="12"
          pathLength={100}
          strokeDasharray={`${Math.min(ratio, 1) * 100} 100`}
          className="stroke-chart-1"
        />
      </svg>
      <span className="absolute inset-0 flex items-center justify-center font-mono text-lg font-semibold tabular-nums">
        {Math.round(ratio * 100)}%
      </span>
    </div>
  )
}

function NodeRow({ node }: { node: GPUNode }) {
  const { t } = useTranslation()
  const { taken, free, unavailable } = nodeUse(node)

  return (
    <li className="space-y-1.5">
      <div className="flex items-baseline gap-2 text-xs">
        <span className="truncate text-sm font-medium" title={node.name}>
          {node.name}
        </span>
        {node.ready ? (
          <span className="truncate text-muted-foreground">
            {[node.product, t(`modelServing.gpus.modes.${node.mode}`)]
              .filter(Boolean)
              .join(' · ')}
          </span>
        ) : (
          <span className="shrink-0 text-destructive">
            {t('modelServing.workbench.status.notReady')}
          </span>
        )}
        <span className="ml-auto shrink-0 font-mono tabular-nums">
          {node.allocated} / {node.capacity}
        </span>
      </div>
      <GPUCells
        parts={[
          { key: 'taken', count: taken, color: 'bg-chart-1' },
          { key: 'free', count: free, color: 'bg-foreground/10' },
          {
            key: 'unavailable',
            count: unavailable,
            color: 'bg-destructive/20',
          },
        ]}
        label={t('modelServing.workbench.gpuNodeUse', {
          node: node.name,
          allocated: taken,
          free,
          unavailable,
        })}
      />
    </li>
  )
}
