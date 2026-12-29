import { useMemo, useState } from 'react'
import { IconCopy, IconPlus, IconTrash } from '@tabler/icons-react'
import { ColumnDef } from '@tanstack/react-table'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { toast } from 'sonner'

import {
  deleteInferenceService,
  useInferenceServices,
  useModelServingStatus,
  useServiceOptions,
  type InferenceService,
} from '@/lib/api/model-serving'
import { useRefreshAfter } from '@/lib/api/model-serving-refresh'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { getAge, translateError } from '@/lib/utils'
import { useCluster } from '@/hooks/use-cluster'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Action, ActionTable } from '@/components/action-table'
import { DeleteConfirmationDialog } from '@/components/delete-confirmation-dialog'
import { EmptyState } from '@/components/model-serving/empty-state'
import { formatGPUSpec } from '@/components/model-serving/gpu-spec'
import { LLMDCard } from '@/components/model-serving/llmd-card'
import { LWSCard } from '@/components/model-serving/lws-card'
import {
  SERVICE_STATUS_ORDER,
  serviceKey,
  serviceStatus,
  useServiceHealth,
  type ServiceStatus,
} from '@/components/model-serving/service-health'
import { engineLabel } from '@/components/model-serving/service-modes'
import { ServiceStatusBadge } from '@/components/model-serving/service-status-badge'
import { useTimeWindow } from '@/components/observability/use-time-window'

type ServiceRow = InferenceService & { status: ServiceStatus }

export function ServicesPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const refreshAfter = useRefreshAfter()
  const { currentCluster } = useCluster()
  const { data, isLoading, error } = useInferenceServices()
  const { data: status } = useModelServingStatus()
  const { data: options } = useServiceOptions()
  // Without metrics a service is only ready or not ready.
  const { data: health } = useServiceHealth(useTimeWindow().end)
  // The services that need attention first, as on the Workbench.
  const rows = useMemo(
    () =>
      (data?.items ?? [])
        .map((service) => ({
          ...service,
          status: serviceStatus(
            service,
            health?.get(serviceKey(service.namespace, service.name))
          ),
        }))
        .sort(
          (a, b) =>
            SERVICE_STATUS_ORDER[a.status] - SERVICE_STATUS_ORDER[b.status]
        ),
    [data, health]
  )
  const lwsMissing = status?.lws === false
  const [deletingService, setDeletingService] =
    useState<InferenceService | null>(null)
  const [isDeleting, setIsDeleting] = useState(false)

  const columns = useMemo<ColumnDef<ServiceRow>[]>(
    () => [
      {
        id: 'status',
        header: t('common.fields.status'),
        cell: ({ row: { original: service } }) => (
          <ServiceStatusBadge status={service.status} />
        ),
      },
      {
        id: 'name',
        header: t('common.fields.name'),
        cell: ({ row: { original: service } }) => (
          <Link
            to={MODEL_SERVING_PATHS.service(service.namespace, service.name)}
            className="font-medium app-link"
          >
            {service.name}
          </Link>
        ),
      },
      {
        id: 'namespace',
        header: t('common.fields.namespace'),
        cell: ({ row: { original: service } }) => service.namespace,
      },
      {
        id: 'model',
        header: t('modelServing.services.model'),
        cell: ({ row: { original: service } }) => service.model,
      },
      {
        id: 'type',
        header: t('common.fields.type'),
        cell: ({ row: { original: service } }) => (
          <Badge variant="secondary">
            {t(`modelServing.modelTypes.${service.modelType}`, {
              defaultValue: service.modelType,
            })}
          </Badge>
        ),
      },
      {
        id: 'runtime',
        header: t('modelServing.services.runtime'),
        cell: ({ row: { original: service } }) =>
          engineLabel(options?.engines, service.runtime),
      },
      {
        id: 'mode',
        header: t('modelServing.services.mode'),
        cell: ({ row: { original: service } }) =>
          t(`modelServing.services.modes.${service.mode}`, {
            defaultValue: service.mode,
          }),
      },
      {
        id: 'published',
        header: t('modelServing.services.published'),
        cell: ({ row: { original: service } }) =>
          service.published ? (
            <Badge variant="outline">{t('common.values.yes')}</Badge>
          ) : (
            <span className="text-muted-foreground">-</span>
          ),
      },
      {
        id: 'ready',
        header: t('common.fields.ready'),
        cell: ({ row: { original: service } }) => (
          <div className="flex flex-wrap gap-1">
            {service.roles.map((role) => (
              <Badge
                key={role.name}
                variant={role.ready ? 'outline' : 'secondary'}
                className="tabular-nums"
              >
                {service.roles.length > 1 &&
                  `${t(`modelServing.roles.${role.name}`, { defaultValue: role.name })} `}
                {role.readyReplicas}/{role.replicas}
                {!!role.restoreReplicas &&
                  ` · ${t('modelServing.services.restores', { count: role.restoreReplicas })}`}
              </Badge>
            ))}
          </div>
        ),
      },
      {
        id: 'gpuCount',
        header: t('modelServing.services.gpuCount'),
        cell: ({ row: { original: service } }) => (
          <span className="font-mono tabular-nums">
            {formatGPUSpec(service, t)}
          </span>
        ),
      },
      {
        id: 'endpoint',
        header: t('modelServing.services.endpoint'),
        cell: ({ row: { original: service } }) => (
          <div className="flex items-center gap-1">
            <code className="rounded bg-muted px-2 py-1 text-xs">
              {service.endpoint}
            </code>
            <Button
              variant="ghost"
              size="sm"
              aria-label={t('common.actions.copy')}
              onClick={() => {
                void navigator.clipboard.writeText(service.endpoint)
                toast.success(t('common.messages.copied'))
              }}
            >
              <IconCopy className="h-4 w-4" />
            </Button>
          </div>
        ),
      },
      {
        id: 'age',
        header: t('common.fields.age'),
        cell: ({ row: { original: service } }) => (
          <span className="text-sm text-muted-foreground">
            {getAge(service.createdAt)}
          </span>
        ),
      },
    ],
    [t, options]
  )

  const actions = useMemo<Action<ServiceRow>[]>(
    () => [
      {
        label: (
          <div className="inline-flex items-center gap-2">
            <IconCopy className="h-4 w-4" />
            {t('modelServing.services.copy')}
          </div>
        ),
        onClick: (service) =>
          currentCluster &&
          navigate(
            MODEL_SERVING_PATHS.serviceCopy(
              currentCluster,
              service.namespace,
              service.name
            )
          ),
      },
      {
        label: (
          <div className="inline-flex items-center gap-2 text-destructive">
            <IconTrash className="h-4 w-4" />
            {t('common.actions.delete')}
          </div>
        ),
        onClick: (service) => setDeletingService(service),
      },
    ],
    [t, navigate, currentCluster]
  )

  const handleDelete = async () => {
    if (!deletingService || !currentCluster) return
    setIsDeleting(true)
    try {
      await deleteInferenceService(
        currentCluster,
        deletingService.namespace,
        deletingService.name
      )
      toast.success(t('modelServing.services.messages.deleted'))
      setDeletingService(null)
      await refreshAfter('inferenceService')
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsDeleting(false)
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
          title={t('modelServing.services.empty')}
          hint={t('modelServing.services.emptyHint')}
        />
      )
    return <ActionTable plain columns={columns} data={rows} actions={actions} />
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex items-center justify-between gap-4">
        <h1 className="text-2xl font-bold">
          {t('modelServing.services.title')}
        </h1>
        <Button
          onClick={() => navigate(MODEL_SERVING_PATHS.serviceCreate)}
          disabled={lwsMissing}
        >
          <IconPlus className="mr-2 h-4 w-4" />
          {t('modelServing.services.create')}
        </Button>
      </div>
      <LWSCard />
      <LLMDCard />
      {renderContent()}

      <DeleteConfirmationDialog
        open={!!deletingService}
        onOpenChange={(open: boolean) => !open && setDeletingService(null)}
        onConfirm={() => void handleDelete()}
        resourceName={deletingService?.name || ''}
        resourceType={t('modelServing.services.resourceType')}
        namespace={deletingService?.namespace}
        isDeleting={isDeleting}
        additionalNote={t('modelServing.services.messages.deleteNote')}
      />
    </div>
  )
}
