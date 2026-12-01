import { useState, type FormEvent } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { toast } from 'sonner'

import {
  scaleInferenceService,
  type InferenceServiceDetail,
} from '@/lib/api/model-serving'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { useCluster } from '@/hooks/use-cluster'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Section } from '@/components/form-layout'

export function ScaleServiceForm({
  service,
  maxRoleReplicas,
}: {
  service: InferenceServiceDetail
  // The most replicas the backend takes for a PD role.
  maxRoleReplicas: number
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { currentCluster } = useCluster()
  const detailPath = MODEL_SERVING_PATHS.service(
    service.namespace,
    service.name
  )
  const isPD = service.mode === 'pd'
  const roleReplicas = (name: string) =>
    String(service.roles.find((role) => role.name === name)?.replicas ?? 1)
  const [replicas, setReplicas] = useState(
    String(service.roles[0]?.replicas ?? 1)
  )
  const [prefillReplicas, setPrefillReplicas] = useState(
    roleReplicas('prefill')
  )
  const [decodeReplicas, setDecodeReplicas] = useState(roleReplicas('decode'))
  // The llm-d Router always runs one replica.
  const llmdRouting = service.deployment?.routing === 'llm-d'
  const [isScaling, setIsScaling] = useState(false)

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!currentCluster) return
    setIsScaling(true)
    try {
      await scaleInferenceService(
        currentCluster,
        service.namespace,
        service.name,
        isPD
          ? {
              prefillReplicas: Number(prefillReplicas),
              decodeReplicas: Number(decodeReplicas),
            }
          : { replicas: Number(replicas) }
      )
      toast.success(t('modelServing.services.messages.scaled'))
      navigate(detailPath)
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsScaling(false)
      // A scale that failed halfway has changed the service too.
      void queryClient.invalidateQueries({
        queryKey: ['model-serving-services'],
      })
    }
  }

  return (
    <form onSubmit={handleSubmit} className="flex max-w-4xl flex-col gap-4">
      <Section title={t('common.fields.replicas')}>
        {isPD ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="scale-prefill-replicas">
                {t('modelServing.services.prefillReplicas')}
              </Label>
              <Input
                id="scale-prefill-replicas"
                type="number"
                min={1}
                max={maxRoleReplicas}
                value={prefillReplicas}
                onChange={(event) => setPrefillReplicas(event.target.value)}
                required
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="scale-decode-replicas">
                {t('modelServing.services.decodeReplicas')}
              </Label>
              <Input
                id="scale-decode-replicas"
                type="number"
                min={1}
                max={maxRoleReplicas}
                value={decodeReplicas}
                onChange={(event) => setDecodeReplicas(event.target.value)}
                required
              />
            </div>
          </div>
        ) : (
          <div className="space-y-2">
            <Label htmlFor="scale-replicas">
              {t('common.fields.replicas')}
            </Label>
            <Input
              id="scale-replicas"
              type="number"
              min={1}
              value={replicas}
              onChange={(event) => setReplicas(event.target.value)}
              required
            />
          </div>
        )}
        {llmdRouting && (
          <p className="text-xs text-muted-foreground">
            {t('modelServing.services.llmdRouterFixed')}
          </p>
        )}
      </Section>
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="ghost" asChild>
          <Link to={detailPath}>{t('common.actions.cancel')}</Link>
        </Button>
        <Button type="submit" disabled={isScaling}>
          {isScaling ? t('common.actions.saving') : t('common.actions.scale')}
        </Button>
      </div>
    </form>
  )
}
