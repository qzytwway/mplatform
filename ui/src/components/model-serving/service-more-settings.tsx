import { useId, useState, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import { flushSync } from 'react-dom'
import { useTranslation } from 'react-i18next'

import type {
  Engine,
  ModelServingStatus,
  ModelType,
  ServiceOptions,
} from '@/lib/api/model-serving'
import { cn } from '@/lib/utils'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { HintLabel } from '@/components/form-layout'
import { NamespaceSelector } from '@/components/selector/namespace-selector'

import { CheckedInput } from './field-error'
import { ServiceEngineFields } from './service-engine-fields'
import { routingOf, type ServiceFormValues } from './service-form'
import { routingBlocker } from './service-modes'
import { ServiceRoutingFields } from './service-routing-fields'
import { ServiceSchedulingFields } from './service-scheduling-fields'

interface ServiceMoreSettingsProps {
  values: ServiceFormValues
  onValuesChange: (patch: Partial<ServiceFormValues>) => void
  engine: Engine
  options: ServiceOptions
  modelType: ModelType | undefined
  status: ModelServingStatus | undefined
  editing?: boolean
}

// ServiceMoreSettings folds away the settings whose defaults suit most new
// services. The fields stay in the page while folded, so the browser still
// checks them, and it unfolds when one is rejected.
export function ServiceMoreSettings({
  values,
  onValuesChange: set,
  engine,
  options,
  modelType,
  status,
  editing = false,
}: ServiceMoreSettingsProps) {
  const { t } = useTranslation()
  const contentId = useId()
  // An edited service may have set any of it.
  const [open, setOpen] = useState(editing)
  const { mode } = values
  const routingBlocked = routingBlocker(modelType, status, options)
  // With one routing to choose from, the section states it instead.
  const routingFixed =
    !!status &&
    !editing &&
    mode !== 'pd' &&
    values.routing === 'default' &&
    routingBlocked

  return (
    <section data-soft-panel className="rounded-2xl bg-card">
      <h2>
        <button
          type="button"
          aria-expanded={open}
          aria-controls={contentId}
          onClick={() => setOpen(!open)}
          className="flex w-full items-center gap-4 rounded-2xl px-6 py-5 text-left focus-visible:outline-2 focus-visible:outline-ring"
        >
          <span className="shrink-0 text-base font-semibold">
            {t('modelServing.services.panels.more')}
          </span>
          <span className="min-w-0 flex-1 truncate text-sm text-muted-foreground">
            {t('modelServing.services.panels.moreContents')}
          </span>
          {values.namespace && (
            <span className="max-w-48 shrink-0 truncate text-sm text-muted-foreground">
              {t('common.fields.namespace')} {values.namespace}
            </span>
          )}
          <ChevronDown
            className={cn(
              'size-4 shrink-0 text-muted-foreground transition-transform',
              open && 'rotate-180'
            )}
            aria-hidden
          />
        </button>
      </h2>
      <div
        id={contentId}
        hidden={!open}
        // Unfolded before the browser moves to the field it rejected, which it
        // cannot do while the field is hidden.
        onInvalidCapture={() => flushSync(() => setOpen(true))}
        className="space-y-8 px-6 pt-1 pb-6"
      >
        <div className={FIELD_GRID}>
          <div className="space-y-2">
            <HintLabel htmlFor="inference-namespace">
              {t('common.fields.namespace')}
            </HintLabel>
            <NamespaceSelector
              id="inference-namespace"
              value={values.namespace}
              onChange={(namespace) => set({ namespace })}
              triggerClassName="border-input bg-muted shadow-none sm:w-full sm:max-w-none"
              disabled={editing}
            />
          </div>
          <div className="space-y-2 @3xl/service-form:col-span-3">
            <HintLabel htmlFor="inference-image">
              {t('common.fields.image')}
            </HintLabel>
            <CheckedInput
              id="inference-image"
              value={values.image}
              onChange={(event) => set({ image: event.target.value })}
              required
            />
          </div>
        </div>
        <FieldGroup title={t('modelServing.services.sections.routing')}>
          {routingFixed ? (
            <p className="text-sm text-muted-foreground">
              {t('modelServing.services.routingFixed', {
                reason:
                  routingBlocked ===
                  'modelServing.services.routingBlockers.noInferencePool'
                    ? t('modelServing.services.inferencePoolInstall')
                    : t('modelServing.services.routingNeedsChat'),
              })}
            </p>
          ) : (
            <div className={FIELD_GRID}>
              <ServiceRoutingFields
                mode={mode}
                routing={routingOf(values)}
                onRoutingChange={(routing) => set({ routing })}
                images={values.llmd}
                onImagesChange={(llmd) => set({ llmd })}
                defaults={options.llmd}
                blocker={routingBlocked}
                editing={editing}
              />
            </div>
          )}
        </FieldGroup>
        {/* An edit keeps the network the service was created with, which its
            detail page shows. */}
        {mode !== 'single' && !editing && (
          <FieldGroup title={t('modelServing.services.sections.network')}>
            {/* Not a choice: the cluster's network decides it. */}
            <p className="text-sm text-muted-foreground">
              {status?.rdmaResource
                ? t('modelServing.services.networkRDMA', {
                    resource: status.rdmaResource,
                  })
                : t('modelServing.services.networkPlain')}
            </p>
          </FieldGroup>
        )}
        <FieldGroup title={t('modelServing.services.sections.engine')}>
          <div className={FIELD_GRID}>
            <ServiceEngineFields
              engine={engine}
              mode={mode}
              modelType={modelType}
              gpuCount={values.gpuCount}
              modeValues={values.modeValues}
              minGPUMemoryFraction={options.minGPUMemoryFraction}
              values={values}
              onValuesChange={set}
            />
            <div className="col-span-2 space-y-2">
              <HintLabel
                htmlFor="inference-extra-args"
                hint={
                  mode === 'pd'
                    ? t('modelServing.services.extraArgsHintPD')
                    : t('modelServing.services.extraArgsHint')
                }
              >
                {t('modelServing.services.extraArgs')}
              </HintLabel>
              <Input
                id="inference-extra-args"
                value={values.extraArgs}
                onChange={(event) => set({ extraArgs: event.target.value })}
                placeholder={t('modelServing.services.example', {
                  value: '--max-model-len 8192',
                })}
                className="font-mono"
              />
            </div>
            <div className="col-span-2 space-y-2">
              <HintLabel
                htmlFor="inference-env"
                hint={t('modelServing.services.envHint')}
              >
                {t('modelServing.services.env')}
              </HintLabel>
              <Textarea
                id="inference-env"
                value={values.env}
                onChange={(event) => set({ env: event.target.value })}
                placeholder={t('modelServing.services.example', {
                  value: 'NCCL_IB_GID_INDEX=3',
                })}
                className="font-mono"
                rows={2}
              />
            </div>
          </div>
        </FieldGroup>
        <FieldGroup title={t('modelServing.services.scheduling')}>
          <div className={FIELD_GRID}>
            <ServiceSchedulingFields
              values={values.scheduling}
              onValuesChange={(scheduling) => set({ scheduling })}
            />
          </div>
        </FieldGroup>
      </div>
    </section>
  )
}

function FieldGroup({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <div className="space-y-3">
      <h3 className="text-sm font-semibold">{title}</h3>
      {children}
    </div>
  )
}

// Two columns until the form is wide enough for four, so selects and
// placeholders are not cut off.
const FIELD_GRID = 'grid grid-cols-2 gap-4 @3xl/service-form:grid-cols-4'
