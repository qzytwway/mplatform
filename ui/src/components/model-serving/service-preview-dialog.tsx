import type { ReactNode, RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import type {
  DeploymentMode,
  InferenceServicePreview,
} from '@/lib/api/model-serving'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { YamlFileTreeViewerNative } from '@/components/yaml-file-tree-viewer-native'

import { ServiceDeploymentCard } from './service-deployment-card'
import { SubmitError, type SubmitFailure } from './submit-error'

// ServicePreviewDialog shows what creating a service would make: how each
// role starts, as the service detail shows it, and the YAML of every object.
// Nothing is created until it is confirmed.
export function ServicePreviewDialog({
  preview,
  mode,
  onClose,
  onConfirm,
  isConfirming,
  failure,
  summary,
  openedBy,
}: {
  preview: InferenceServicePreview | null
  mode: DeploymentMode
  onClose: () => void
  onConfirm: () => void
  isConfirming: boolean
  // Why it could not be created.
  failure?: SubmitFailure
  // What the service asks for, read before its arguments and YAML.
  summary?: ReactNode
  // Gets the focus back on closing. It is disabled while the preview renders,
  // which loses the focus before the dialog opens.
  openedBy: RefObject<HTMLButtonElement | null>
}) {
  const { t } = useTranslation()

  return (
    <Dialog open={!!preview} onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        className="flex h-[calc(100dvh-4rem)] w-[calc(100vw-4rem)] !max-w-[calc(100vw-4rem)] flex-col overflow-hidden"
        onCloseAutoFocus={() => openedBy.current?.focus()}
      >
        <DialogHeader>
          <DialogTitle>{t('modelServing.services.preview.title')}</DialogTitle>
          <DialogDescription>
            {t('modelServing.services.preview.description')}
          </DialogDescription>
        </DialogHeader>
        {preview && summary && <div className="border-y py-3">{summary}</div>}
        {preview && (
          <Tabs defaultValue="args" className="min-h-0 flex-1 gap-3">
            <TabsList>
              <TabsTrigger value="args">
                {t('modelServing.services.preview.args')}
              </TabsTrigger>
              <TabsTrigger value="yaml">
                {t('modelServing.services.preview.yaml')}
              </TabsTrigger>
            </TabsList>
            <TabsContent value="args" className="min-h-0 overflow-y-auto pr-1">
              <ServiceDeploymentCard config={preview.deployment} mode={mode} />
            </TabsContent>
            <TabsContent value="yaml" className="flex min-h-0 flex-col">
              <YamlFileTreeViewerNative
                files={preview.resources}
                title={t('modelServing.services.preview.yaml')}
                emptyMessage={t('modelServing.services.preview.empty')}
                fillHeight
              />
            </TabsContent>
          </Tabs>
        )}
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
          <Button type="button" onClick={onConfirm} disabled={isConfirming}>
            {isConfirming
              ? t('common.messages.creating')
              : t('modelServing.services.preview.confirm')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
