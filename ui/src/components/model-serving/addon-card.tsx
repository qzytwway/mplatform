import { useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { GPUComponent } from '@/lib/api/model-serving'
import { translateError } from '@/lib/utils'
import { useCluster } from '@/hooks/use-cluster'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { ChartRequirement } from '@/components/chart-requirement'
import { DeleteConfirmationDialog } from '@/components/delete-confirmation-dialog'
import { ImageSourceNote } from '@/components/image-source-note'

interface AddonCardProps {
  // Its texts are the modelServing.<name> translations.
  name: 'lws' | 'fluid' | 'llmd' | 'gpuOperator' | 'hami'
  installed: boolean
  // The chart in the local chart directory, which an install uses.
  chart: GPUComponent['chart']
  // The version shown next to an installed Add-on.
  version?: string
  // What the uninstall confirmation asks to be typed.
  resourceName: string
  install: () => Promise<unknown>
  uninstall: () => Promise<unknown>
  // The queries to read again after either.
  invalidates: string[]
  // Said about the cluster before installing.
  note?: string
  // Why it cannot be installed, which also keeps it from being installed.
  blocker?: string
  installDisabled?: boolean
  children?: ReactNode
}

// AddonCard offers to install an Add-on into the current cluster, and to
// uninstall one that is there.
export function AddonCard({
  name,
  installed,
  chart,
  version,
  resourceName,
  install,
  uninstall,
  invalidates,
  note,
  blocker,
  installDisabled = false,
  children,
}: AddonCardProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const { currentCluster } = useCluster()
  const [isInstalling, setIsInstalling] = useState(false)
  const [confirmingUninstall, setConfirmingUninstall] = useState(false)
  const [isUninstalling, setIsUninstalling] = useState(false)
  const title = t(`modelServing.${name}.title`)

  const refresh = () =>
    Promise.all(
      invalidates.map((key) =>
        queryClient.invalidateQueries({ queryKey: [key] })
      )
    )

  const handleInstall = async () => {
    setIsInstalling(true)
    try {
      await install()
      toast.success(t(`modelServing.${name}.messages.installed`))
      await refresh()
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsInstalling(false)
    }
  }

  const handleUninstall = async () => {
    setIsUninstalling(true)
    try {
      await uninstall()
      toast.success(t(`modelServing.${name}.messages.uninstalled`))
      setConfirmingUninstall(false)
      await refresh()
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsUninstalling(false)
    }
  }

  if (installed) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border px-4 py-2 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-muted-foreground">
            {t(`modelServing.${name}.installed`)}
          </span>
          {version && <Badge variant="outline">{version}</Badge>}
        </div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => setConfirmingUninstall(true)}
        >
          {t('modelServing.addons.uninstall')}
        </Button>
        <DeleteConfirmationDialog
          open={confirmingUninstall}
          onOpenChange={setConfirmingUninstall}
          resourceName={resourceName}
          resourceType={title}
          onConfirm={() => void handleUninstall()}
          isDeleting={isUninstalling}
          additionalNote={t(`modelServing.${name}.messages.uninstallNote`)}
        />
      </div>
    )
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        <p className="text-sm text-muted-foreground">
          {t(`modelServing.${name}.description`)}
        </p>
        {note && <p className="text-sm text-muted-foreground">{note}</p>}
        <div className="space-y-2 rounded-md border bg-muted/40 p-3 text-sm">
          <p className="text-muted-foreground">
            {t('modelServing.addons.chartHint')}
          </p>
          <ChartRequirement
            chart={chart}
            missingLabel={t('modelServing.addons.chartMissing')}
          />
          {currentCluster && <ImageSourceNote cluster={currentCluster} />}
        </div>
        {children}
        {blocker && <p className="text-sm text-muted-foreground">{blocker}</p>}
        <Button
          onClick={() => void handleInstall()}
          disabled={
            isInstalling || !chart.version || !!blocker || installDisabled
          }
        >
          {isInstalling
            ? t('modelServing.addons.installing')
            : t('modelServing.addons.install')}
        </Button>
      </CardContent>
    </Card>
  )
}
