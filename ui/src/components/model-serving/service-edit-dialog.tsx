import type { ReactNode, RefObject } from 'react'
import { IconArrowRight } from '@tabler/icons-react'
import { useTranslation } from 'react-i18next'

import type { GPUNode, InferenceServiceDetail } from '@/lib/api/model-serving'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

import type { EditChange, EditField, LineChanges } from './service-edit-changes'
import type { ServiceFormValues } from './service-form'
import { gpuFit } from './service-gpu-plan'
import { ServiceGPUSummary, Warning } from './service-gpu-summary'
import { SubmitError, type SubmitFailure } from './submit-error'

const FIELD_LABELS: Record<EditField, string> = {
  image: 'common.fields.image',
  gpuType: 'modelServing.services.gpuType',
  gpuCount: 'modelServing.services.gpuCount',
  groupSize: 'modelServing.services.nodesPerReplica',
  vgpuMemory: 'modelServing.services.vgpuMemory',
  vgpuCores: 'modelServing.services.vgpuCores',
  cpu: 'common.fields.cpu',
  memory: 'common.fields.memory',
  nodeName: 'common.fields.node',
  extraArgs: 'modelServing.services.extraArgs',
  env: 'modelServing.services.env',
  nodeSelector: 'modelServing.services.nodeSelector',
  tolerations: 'modelServing.services.tolerations',
  priorityClassName: 'modelServing.services.priorityClass',
  contextLength: 'modelServing.services.engine.contextLength',
  maxRunningRequests: 'modelServing.services.engine.maxRunningRequests',
  gpuMemoryFraction: 'modelServing.services.engine.gpuMemoryFraction',
  toolCallParser: 'modelServing.services.engine.toolCallParser',
  reasoningParser: 'modelServing.services.engine.reasoningParser',
  eppImage: 'modelServing.services.llmdImages.eppImage',
  proxyImage: 'modelServing.services.llmdImages.proxyImage',
  sidecarImage: 'modelServing.services.llmdImages.sidecarImage',
}

// What the form says of a setting left empty.
const UNSET: Partial<Record<EditField, string>> = {
  vgpuMemory: 'modelServing.services.editConfirm.unset.vgpuMemory',
  vgpuCores: 'modelServing.services.editConfirm.unset.vgpuCores',
  cpu: 'modelServing.services.notReserved',
  memory: 'modelServing.services.notReserved',
  nodeName: 'modelServing.services.anyNode',
  priorityClassName: 'modelServing.services.noPriorityClass',
  contextLength: 'modelServing.services.engine.engineDefault',
  maxRunningRequests: 'modelServing.services.engine.engineDefault',
  gpuMemoryFraction: 'modelServing.services.engine.engineDefault',
  toolCallParser: 'modelServing.services.engine.parserOff',
  reasoningParser: 'modelServing.services.engine.parserOff',
  eppImage: 'modelServing.services.editConfirm.unset.llmdImage',
  proxyImage: 'modelServing.services.editConfirm.unset.llmdImage',
  sidecarImage: 'modelServing.services.editConfirm.unset.llmdImage',
}

interface ServiceEditDialogProps {
  open: boolean
  // The edited settings, with the replicas the service has now.
  values: ServiceFormValues
  changes: EditChange[]
  // The GPU nodes without what the service holds, undefined while unknown.
  nodes: GPUNode[] | undefined
  nodesFailed: boolean
  // The service as it is now, undefined while loading or after failing.
  service: InferenceServiceDetail | undefined
  serviceFailed: boolean
  onClose: () => void
  onConfirm: () => void
  isConfirming: boolean
  // Why it could not be saved.
  failure?: SubmitFailure
  // Gets the focus back on closing.
  openedBy: RefObject<HTMLButtonElement | null>
}

// ServiceEditDialog says what saving an edit does to the service and which
// settings it changes. Nothing is saved until it is confirmed.
export function ServiceEditDialog({
  open,
  values,
  changes,
  nodes,
  nodesFailed,
  service,
  serviceFailed,
  onClose,
  onConfirm,
  isConfirming,
  failure,
  openedBy,
}: ServiceEditDialogProps) {
  const { t } = useTranslation()
  const pd = values.mode === 'pd'
  const stopped = !!service?.stopped
  const roles = (service?.roles ?? []).filter(({ name }) => name !== 'router')
  // Replicas are replaced one at a time without extra ones, so a role of one
  // replica has none left to serve, and neither may one where no more than one
  // is ready.
  const down = stopped ? [] : roles.filter(({ replicas }) => replicas <= 1)
  const atRisk = stopped
    ? []
    : roles.filter(
        ({ replicas, readyReplicas }) => replicas > 1 && readyReplicas <= 1
      )
  const mayInterrupt = down.length > 0 || atRisk.length > 0
  const fit = nodes && !nodesFailed ? gpuFit(values, nodes) : undefined
  const noRoom = !!fit && !fit.fits
  const outcome =
    pd || atRisk.length ? 'partway' : down.length ? 'down' : 'rolling'
  // Submitting the same settings again leaves the pods as they are.
  const unchanged = changes.length === 0
  const roleName = (name: string) =>
    pd
      ? `${t(`modelServing.roles.${name}`)}${t('modelServing.services.editConfirm.roleSeparator')}`
      : ''

  return (
    <Dialog open={open} onOpenChange={(next) => !next && onClose()}>
      <DialogContent
        className="flex max-h-[calc(100dvh-4rem)] flex-col overflow-hidden sm:max-w-2xl"
        onCloseAutoFocus={() => openedBy.current?.focus()}
      >
        <DialogHeader>
          <DialogTitle>
            {t('modelServing.services.editConfirm.title')}
          </DialogTitle>
          <DialogDescription>
            {t('modelServing.services.editConfirm.description')}
          </DialogDescription>
        </DialogHeader>
        <div className="min-h-0 space-y-4 overflow-y-auto text-sm">
          {!unchanged && (
            <>
              <div className="space-y-1">
                {!service ? (
                  <p>
                    <Warning>
                      {t('modelServing.services.editConfirm.unknown')}
                    </Warning>
                  </p>
                ) : stopped ? (
                  <p>{t('modelServing.services.editConfirm.stopped')}</p>
                ) : (
                  !mayInterrupt && (
                    <p>{t('modelServing.services.editConfirm.rolling')}</p>
                  )
                )}
                {down.map(({ name }) => (
                  <p key={name}>
                    <Warning>
                      {roleName(name)}
                      {t('modelServing.services.editConfirm.interrupts')}
                    </Warning>
                  </p>
                ))}
                {atRisk.map(({ name, replicas, readyReplicas }) => (
                  <p key={name}>
                    <Warning>
                      {roleName(name)}
                      {t('modelServing.services.editConfirm.atRisk', {
                        ready: readyReplicas,
                        replicas,
                      })}
                    </Warning>
                  </p>
                ))}
                {mayInterrupt && service?.published && (
                  <p>{t('modelServing.services.editConfirm.published')}</p>
                )}
                {pd && !stopped && (
                  <p>{t('modelServing.services.editConfirm.pdVersions')}</p>
                )}
              </div>
              <div className="space-y-2 border-y py-3">
                <ServiceGPUSummary
                  values={values}
                  nodes={nodes}
                  failed={nodesFailed}
                  serviceFailed={serviceFailed}
                  editing
                />
                {stopped && (
                  <p className="text-muted-foreground">
                    {t('modelServing.services.gpuSummary.whenStarted')}
                  </p>
                )}
                {noRoom && !stopped && (
                  <p className="font-semibold">
                    <Warning>
                      {t(`modelServing.services.editConfirm.noRoom.${outcome}`)}
                    </Warning>
                  </p>
                )}
              </div>
            </>
          )}
          {unchanged ? (
            <p>{t('modelServing.services.editConfirm.unchanged')}</p>
          ) : (
            <div className="space-y-2">
              <h3 className="font-semibold">
                {t('modelServing.services.editConfirm.changes')}
              </h3>
              <dl className="divide-y">
                {changes.map((change) => (
                  <ChangeRow
                    key={`${change.role ?? ''}.${change.field}`}
                    change={change}
                    vgpu={values.gpuType === 'vgpu'}
                  />
                ))}
              </dl>
            </div>
          )}
        </div>
        {failure && <SubmitError failure={failure} />}
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={onClose}
            disabled={isConfirming}
          >
            {t('modelServing.services.preview.back')}
          </Button>
          <Button
            type="button"
            variant={
              !unchanged && (!service || mayInterrupt || noRoom)
                ? 'destructive'
                : 'default'
            }
            onClick={onConfirm}
            disabled={isConfirming}
          >
            {isConfirming
              ? t('common.actions.saving')
              : t('modelServing.services.editConfirm.confirm')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function ChangeRow({ change, vgpu }: { change: EditChange; vgpu: boolean }) {
  const { t } = useTranslation()
  const { field, role } = change
  const label =
    field === 'gpuCount' && vgpu
      ? t('modelServing.services.vgpuCount')
      : t(FIELD_LABELS[field])

  return (
    <div className="grid grid-cols-[12rem_minmax(0,1fr)] gap-4 py-2">
      <dt className="text-muted-foreground">
        {role && `${t(`modelServing.roles.${role}`)} · `}
        {label}
      </dt>
      <dd className="min-w-0 break-words">
        {'lines' in change ? (
          <Lines lines={change.lines} />
        ) : (
          <span className="flex flex-wrap items-center gap-x-2">
            <span className="min-w-0 break-all text-muted-foreground">
              <SettingValue change={change} value={change.before} />
            </span>
            <IconArrowRight
              className="size-3.5 shrink-0"
              role="img"
              aria-label={t('modelServing.services.editConfirm.becomes')}
            />
            <span className="min-w-0 font-medium break-all">
              <SettingValue change={change} value={change.after} />
            </span>
          </span>
        )}
      </dd>
    </div>
  )
}

function SettingValue({
  change: { field, role },
  value,
}: {
  change: EditChange
  value: string
}): ReactNode {
  const { t } = useTranslation()
  if (field === 'gpuType') return t(`modelServing.services.gpuTypes.${value}`)
  if (value) return value
  // A PD role without its own arguments has none; the service's still apply.
  if (role && field !== 'extraArgs')
    return t('modelServing.services.inheritService')
  return t(UNSET[field] ?? 'modelServing.services.editConfirm.unset.none')
}

function Lines({ lines }: { lines: LineChanges }) {
  const { t } = useTranslation()
  if (lines.reordered)
    return t('modelServing.services.editConfirm.lines.reordered')
  return (
    <ul className="space-y-1">
      {(['added', 'removed', 'modified'] as const).flatMap((kind) =>
        lines[kind].map((line) => (
          <li key={`${kind} ${line}`} className="flex gap-2">
            <span className="shrink-0 text-muted-foreground">
              {t(`modelServing.services.editConfirm.lines.${kind}`)}
            </span>
            <span className="min-w-0 font-mono break-all">{line}</span>
          </li>
        ))
      )}
    </ul>
  )
}
