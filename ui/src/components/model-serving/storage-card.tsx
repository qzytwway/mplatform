import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { toast } from 'sonner'

import { deleteModelStorage, useModelStorage } from '@/lib/api/model-serving'
import { useRefreshAfter } from '@/lib/api/model-serving-refresh'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { DeleteConfirmationDialog } from '@/components/delete-confirmation-dialog'

import { Section } from './section'

export function StorageCard() {
  const { t } = useTranslation()
  const refreshAfter = useRefreshAfter()
  const { data, isLoading, error } = useModelStorage()
  const [confirmingDelete, setConfirmingDelete] = useState(false)
  const [isDeleting, setIsDeleting] = useState(false)
  const storage = data?.storage ?? null

  const handleDelete = async () => {
    setIsDeleting(true)
    try {
      await deleteModelStorage()
      toast.success(t('modelServing.storage.messages.deleted'))
      setConfirmingDelete(false)
      await refreshAfter('storage')
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsDeleting(false)
    }
  }

  const renderContent = () => {
    if (isLoading) return <Skeleton className="h-24 w-full" />
    if (error)
      return (
        <p className="text-sm text-destructive">{translateError(error, t)}</p>
      )
    if (!storage)
      return (
        <p className="text-sm text-muted-foreground">
          {t('modelServing.storage.empty')}
        </p>
      )
    return (
      <dl className="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[10rem_1fr]">
        <dt className="text-muted-foreground">
          {t('modelServing.storage.endpoint')}
        </dt>
        <dd className="font-mono break-all">{storage.endpoint}</dd>
        <dt className="text-muted-foreground">
          {t('modelServing.storage.bucket')}
        </dt>
        <dd className="font-mono">{storage.bucket}</dd>
        <dt className="text-muted-foreground">
          {t('modelServing.storage.region')}
        </dt>
        <dd className="font-mono">{storage.region || '-'}</dd>
        <dt className="text-muted-foreground">
          {t('modelServing.storage.accessKey')}
        </dt>
        <dd className="font-mono break-all">{storage.accessKey}</dd>
        <dt className="text-muted-foreground">
          {t('modelServing.storage.downloaderImage')}
        </dt>
        <dd className="font-mono break-all">{storage.downloaderImage}</dd>
      </dl>
    )
  }

  return (
    <Section
      title={t('modelServing.storage.title')}
      hint={t('modelServing.storage.description')}
      actions={
        !isLoading &&
        !error && (
          <>
            {storage && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => setConfirmingDelete(true)}
              >
                {t('common.actions.delete')}
              </Button>
            )}
            <Button variant="outline" size="sm" asChild>
              <Link to={MODEL_SERVING_PATHS.storage}>
                {storage
                  ? t('common.actions.edit')
                  : t('modelServing.storage.configure')}
              </Link>
            </Button>
          </>
        )
      }
    >
      {renderContent()}

      <DeleteConfirmationDialog
        open={confirmingDelete}
        onOpenChange={setConfirmingDelete}
        resourceName={storage?.bucket ?? ''}
        resourceType={t('modelServing.storage.title')}
        onConfirm={() => void handleDelete()}
        isDeleting={isDeleting}
        additionalNote={t('modelServing.storage.messages.deleteNote')}
      />
    </Section>
  )
}
