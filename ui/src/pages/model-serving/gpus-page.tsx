import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  setGPUNodeMode,
  useGPUComponents,
  useGPUNodes,
  type GPUMode,
  type GPUNode,
} from '@/lib/api/model-serving'
import { useRefreshAfter } from '@/lib/api/model-serving-refresh'
import { translateError } from '@/lib/utils'
import { useCluster } from '@/hooks/use-cluster'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { ConfirmDialog } from '@/components/model-serving/confirm-dialog'
import { EmptyState } from '@/components/model-serving/empty-state'
import { GPUComponentCards } from '@/components/model-serving/gpu-component-cards'
import { Section } from '@/components/model-serving/section'

export function GPUsPage() {
  const { t } = useTranslation()
  const refreshAfter = useRefreshAfter()
  const { currentCluster } = useCluster()
  const { data, isLoading, error } = useGPUNodes()
  const { data: components } = useGPUComponents()
  const [switching, setSwitching] = useState<GPUNode | null>(null)
  const [isSwitching, setIsSwitching] = useState(false)

  const targetMode = (node: GPUNode): GPUMode =>
    node.mode === 'vgpu' ? 'whole' : 'vgpu'

  // Each mode is served by a component the platform installs.
  const switchBlocker = (node: GPUNode) => {
    if (!components?.gpuOperator.installed)
      return t('modelServing.gpus.switchBlockers.gpuOperator')
    if (targetMode(node) === 'vgpu' && !components.hami.installed)
      return t('modelServing.gpus.switchBlockers.hami')
    return undefined
  }

  const handleSwitch = async () => {
    if (!switching || !currentCluster) return
    setIsSwitching(true)
    try {
      await setGPUNodeMode(
        currentCluster,
        switching.name,
        targetMode(switching)
      )
      toast.success(t('modelServing.gpus.messages.modeChanged'))
      setSwitching(null)
      await refreshAfter('gpuNodeMode')
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsSwitching(false)
    }
  }

  const renderContent = () => {
    if (isLoading) return <Skeleton className="h-64 w-full" />
    if (error || !data)
      return (
        <p className="text-sm text-destructive">{translateError(error, t)}</p>
      )
    if (data.items.length === 0)
      return (
        <EmptyState
          title={t('modelServing.gpus.empty')}
          hint={t('modelServing.gpus.emptyHint')}
        />
      )
    // The nodes that are not ready first, as on the Workbench.
    const nodes = [...data.items].sort(
      (a, b) => Number(a.ready) - Number(b.ready)
    )
    return (
      <Section
        title={t('modelServing.workbench.gpuNodes')}
        hint={t('modelServing.gpus.countHint')}
      >
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('common.fields.node')}</TableHead>
              <TableHead>{t('modelServing.gpus.product')}</TableHead>
              <TableHead>{t('modelServing.gpus.mode')}</TableHead>
              <TableHead className="w-64">
                {t('modelServing.gpus.allocated')}
              </TableHead>
              <TableHead className="text-right">
                {t('common.fields.allocatable')}
              </TableHead>
              <TableHead>{t('common.fields.status')}</TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody>
            {nodes.map((node) => {
              const blocker = switchBlocker(node)
              return (
                <TableRow key={node.name}>
                  <TableCell className="font-medium">{node.name}</TableCell>
                  <TableCell>{node.product || '-'}</TableCell>
                  <TableCell>
                    <Badge variant="outline">
                      {t(`modelServing.gpus.modes.${node.mode}`)}
                    </Badge>
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-3">
                      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
                        <div
                          className="h-full rounded-full bg-chart-1"
                          style={{
                            width: `${node.capacity ? (node.allocated / node.capacity) * 100 : 0}%`,
                          }}
                        />
                      </div>
                      <span className="shrink-0 font-mono tabular-nums">
                        {node.allocated} / {node.capacity}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="text-right font-mono tabular-nums">
                    {node.allocatable}
                  </TableCell>
                  <TableCell>
                    <span
                      className={`flex items-center gap-2 ${node.ready ? '' : 'text-destructive'}`}
                    >
                      <span
                        className={`size-1.5 rounded-full ${node.ready ? 'bg-success' : 'bg-destructive'}`}
                      />
                      {node.ready
                        ? t('common.fields.ready')
                        : t('common.messages.notReady')}
                    </span>
                  </TableCell>
                  <TableCell className="text-right">
                    {/* Disabled buttons get no pointer events, so the
                          wrapper shows why switching is unavailable. */}
                    <span title={blocker} className="inline-block">
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={!!blocker}
                        onClick={() => setSwitching(node)}
                      >
                        {t(`modelServing.gpus.switchTo.${targetMode(node)}`)}
                      </Button>
                    </span>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </Section>
    )
  }

  return (
    <div className="flex flex-col gap-6">
      <h1 className="text-2xl font-bold">{t('modelServing.gpus.title')}</h1>
      <GPUComponentCards />
      {renderContent()}
      <ConfirmDialog
        open={!!switching}
        onOpenChange={(open) => !open && setSwitching(null)}
        title={t('modelServing.gpus.switchTitle')}
        description={
          switching
            ? t('modelServing.gpus.switchDescription', {
                node: switching.name,
                mode: t(`modelServing.gpus.modes.${targetMode(switching)}`),
              })
            : ''
        }
        confirmLabel={
          switching
            ? t(`modelServing.gpus.switchTo.${targetMode(switching)}`)
            : ''
        }
        onConfirm={() => void handleSwitch()}
        isPending={isSwitching}
      />
    </div>
  )
}
