import { useTranslation } from 'react-i18next'

import type { DeploymentMode, LLMDImages } from '@/lib/api/model-serving'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { HintLabel } from '@/components/form-layout'

import type { LLMDImageValues, RoutingChoice } from './service-form'

const IMAGE_FIELDS = ['eppImage', 'proxyImage', 'sidecarImage'] as const

interface ServiceRoutingFieldsProps {
  mode: DeploymentMode
  routing: RoutingChoice
  onRoutingChange: (routing: RoutingChoice) => void
  images: LLMDImageValues
  onImagesChange: (images: LLMDImageValues) => void
  // The images the backend runs for empty fields.
  defaults: Required<LLMDImages>
  // The i18n key of why llm-d cannot be chosen, if it cannot.
  blocker?: string
  // Where the InferencePool CRD installs from, shown while it is missing.
  inferencePoolManifest?: string
  // A PD service routed by llm-d in the node network, which the backend
  // rejects.
  hostNetworkConflict?: boolean
  // Each routing creates objects the other does not have.
  editing?: boolean
}

// ServiceRoutingFields chooses how requests reach the serving pods. Its
// fields fill the caller's grid.
export function ServiceRoutingFields({
  mode,
  routing,
  onRoutingChange,
  images,
  onImagesChange,
  defaults,
  blocker,
  inferencePoolManifest,
  hostNetworkConflict = false,
  editing = false,
}: ServiceRoutingFieldsProps) {
  const { t } = useTranslation()
  // The routing of a service being edited is locked, whatever the cluster has.
  const reason = editing ? undefined : blocker
  // The default for PD is the Engine's router, otherwise the OpenAI Service.
  const defaultLabel = mode === 'pd' ? 'defaultPD' : 'default'
  // Only PD decode pods run the routing proxy.
  const imageFields = IMAGE_FIELDS.filter(
    (field) => field !== 'sidecarImage' || mode === 'pd'
  )
  const missingCRD =
    reason === 'modelServing.services.routingBlockers.noInferencePool'

  return (
    <>
      <div className="space-y-2">
        <HintLabel
          htmlFor="inference-routing"
          hint={t(
            `modelServing.services.routingHints.${routing === 'llm-d' ? 'llm-d' : defaultLabel}`
          )}
        >
          {t('modelServing.services.routing')}
        </HintLabel>
        <Select
          value={routing}
          onValueChange={(value) => onRoutingChange(value as RoutingChoice)}
          disabled={editing}
        >
          <SelectTrigger id="inference-routing" className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="default">
              {t(`modelServing.services.routings.${defaultLabel}`)}
            </SelectItem>
            <SelectItem value="llm-d" disabled={!!reason}>
              {t('modelServing.services.routings.llm-d')}
              {reason ? ` (${t(reason)})` : ''}
            </SelectItem>
          </SelectContent>
        </Select>
      </div>
      {routing === 'llm-d' &&
        imageFields.map((field) => (
          <div key={field} className="space-y-2">
            <HintLabel
              htmlFor={`inference-llmd-${field}`}
              hint={t(`modelServing.services.llmdImageHints.${field}`)}
            >
              {t(`modelServing.services.llmdImages.${field}`)}
            </HintLabel>
            <Input
              id={`inference-llmd-${field}`}
              value={images[field]}
              onChange={(event) =>
                onImagesChange({ ...images, [field]: event.target.value })
              }
              placeholder={defaults[field]}
              className="font-mono"
            />
          </div>
        ))}
      {/* Long, so it gets the full width rather than its field's column. */}
      {routing === 'llm-d' && (
        <p className="col-span-full text-xs text-muted-foreground">
          {t('modelServing.services.llmdRouterNote')}
        </p>
      )}
      {hostNetworkConflict && (
        <p className="col-span-full text-xs text-destructive">
          {t('modelServing.services.llmdHostNetwork')}
        </p>
      )}
      {missingCRD && inferencePoolManifest && (
        <div className="col-span-full space-y-1 text-xs text-muted-foreground">
          <p>{t('modelServing.services.inferencePoolInstall')}</p>
          <pre className="rounded-md bg-muted p-2 font-mono break-all whitespace-pre-wrap">
            kubectl apply -f {inferencePoolManifest}
          </pre>
        </div>
      )}
    </>
  )
}
