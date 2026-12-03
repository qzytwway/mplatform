import { useState, type FormEvent, type ReactNode } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link, useNavigate } from 'react-router-dom'
import { toast } from 'sonner'

import {
  createInferenceService,
  previewInferenceService,
  updateInferenceService,
  useGPUComponents,
  useGPUNodes,
  useModelServingStatus,
  useServedModels,
  type Engine,
  type GPUMode,
  type InferenceRuntime,
  type InferenceServicePreview,
  type ModelType,
  type ServiceOptions,
} from '@/lib/api/model-serving'
import { useRefreshAfter } from '@/lib/api/model-serving-refresh'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { useCluster } from '@/hooks/use-cluster'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { HintLabel } from '@/components/form-layout'
import { NamespaceSelector } from '@/components/selector/namespace-selector'

import { ServiceEngineFields } from './service-engine-fields'
import {
  ANY_NODE,
  requestFromFormValues,
  routingOf,
  type ServiceFormValues,
  type VGPUMemoryUnit,
} from './service-form'
import {
  changeEngine,
  changeGPUType,
  changeMode,
  changeModel,
  incompleteReason,
} from './service-form-changes'
import { ServiceGPUSummary } from './service-gpu-summary'
import { ServiceModeFields } from './service-mode-fields'
import { modeBlocker, routingBlocker } from './service-modes'
import { ServicePreviewDialog } from './service-preview-dialog'
import { ServiceRoutingFields } from './service-routing-fields'
import { ServiceSchedulingFields } from './service-scheduling-fields'

interface ServiceConfigFormProps {
  initial: ServiceFormValues
  // The Engine catalog and limits, whose rules the form follows.
  options: ServiceOptions
  // Editing keeps the name, namespace, model, Engine and mode, and leaves
  // replicas to scaling.
  editing?: boolean
}

export function ServiceConfigForm({
  initial,
  options,
  editing = false,
}: ServiceConfigFormProps) {
  const { engines } = options
  const { t } = useTranslation()
  const navigate = useNavigate()
  const refreshAfter = useRefreshAfter()
  const { currentCluster } = useCluster()
  const { data: models } = useServedModels()
  const { data: gpuNodes, isError: gpuNodesFailed } = useGPUNodes()
  const { data: status } = useModelServingStatus()
  const { data: gpuComponents } = useGPUComponents()
  const [values, setValues] = useState(initial)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [isPreviewing, setIsPreviewing] = useState(false)
  const [preview, setPreview] = useState<InferenceServicePreview | null>(null)
  // Why the browser rejected the name, so the rule shows under it. A name
  // typed in another mode can be too long for PD's shorter limit.
  const [nameError, setNameError] = useState<
    'missing' | 'tooLong' | 'format' | undefined
  >()
  // Starts open when anything in it is set, so it is not hidden.
  const [advancedOpen, setAdvancedOpen] = useState(() => {
    const { extraArgs, env, scheduling } = initial
    return !!(
      extraArgs ||
      env ||
      scheduling.nodeSelector ||
      scheduling.tolerations ||
      scheduling.priorityClassName
    )
  })
  const set = (patch: Partial<ServiceFormValues>) =>
    setValues((current) => ({ ...current, ...patch }))
  const { mode, runtime, image, gpuType, modeValues } = values
  const engineOf = (name: InferenceRuntime) =>
    engines.find((item) => item.name === name) ?? engines[0]
  // Applies a change to the latest values, with the Engine they run.
  const change = (
    apply: (current: ServiceFormValues, engine: Engine) => ServiceFormValues
  ) => setValues((current) => apply(current, engineOf(current.runtime)))
  const engine = engineOf(runtime)

  const modelTypeOf = (id: string): ModelType | undefined =>
    models?.items.find((model) => String(model.id) === id)?.type
  const modelType = modelTypeOf(values.modelId)
  const hamiInstalled = !!gpuComponents?.hami.installed
  const modeNodes = gpuNodes?.items.filter((node) => node.mode === gpuType)
  const gpuCountLabel =
    gpuType === 'vgpu'
      ? t('modelServing.services.vgpuCount')
      : t('modelServing.services.gpuCount')

  const detailPath = MODEL_SERVING_PATHS.service(values.namespace, values.name)
  const maxNameLength =
    mode === 'pd' ? options.maxPDNameLength : options.maxNameLength
  const blockedBy = incompleteReason(values, engine)
  const routingBlocked = routingBlocker(modelType, status, options)
  // With one routing to choose from, the section states it instead.
  const routingFixed =
    !!status &&
    !editing &&
    mode !== 'pd' &&
    values.routing === 'default' &&
    routingBlocked
  // A new service's GPUs; an edited one already holds its own.
  const gpuSummary = editing ? null : (
    <ServiceGPUSummary
      values={values}
      nodes={gpuNodes?.items}
      failed={gpuNodesFailed}
    />
  )

  const save = async () => {
    if (!currentCluster) return
    setIsSubmitting(true)
    try {
      const request = requestFromFormValues(values)
      if (editing) {
        await updateInferenceService(
          currentCluster,
          values.namespace,
          values.name,
          request
        )
        toast.success(t('modelServing.services.messages.updated'))
      } else {
        await createInferenceService(currentCluster, request)
        toast.success(t('modelServing.services.messages.created'))
      }
      await refreshAfter('inferenceService')
      navigate(detailPath)
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsSubmitting(false)
    }
  }

  // A new service is shown before it is created, and the preview dialog
  // confirms it.
  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!currentCluster) return
    if (editing) {
      await save()
      return
    }
    setIsPreviewing(true)
    try {
      setPreview(
        await previewInferenceService(
          currentCluster,
          requestFromFormValues(values)
        )
      )
    } catch (err) {
      toast.error(translateError(err, t))
    } finally {
      setIsPreviewing(false)
    }
  }

  return (
    // Fields the browser scrolls to on an error clear the sticky header and
    // the action bar.
    <form
      onSubmit={handleSubmit}
      className="@container/service-form flex flex-col gap-4 [&_:is(input,textarea,button)]:scroll-mt-24 [&_:is(input,textarea,button)]:scroll-mb-32"
    >
      {editing && (
        <Alert>
          <AlertDescription className="space-y-1">
            <p>{t('modelServing.services.editWarning')}</p>
            {mode === 'pd' && <p>{t('modelServing.services.editPDWarning')}</p>}
          </AlertDescription>
        </Alert>
      )}
      <div className="space-y-6">
        <div className={FIELD_GRID}>
          <div className="space-y-2">
            <HintLabel
              htmlFor="inference-name"
              hint={
                editing ? (
                  t('modelServing.services.editLockedHint')
                ) : (
                  <>
                    <p>{t('modelServing.services.nameFormat')}</p>
                    <p>{t('modelServing.services.nameHint')}</p>
                    {mode === 'pd' && (
                      <p>
                        {t('modelServing.services.pdNameHint', {
                          max: options.maxPDNameLength,
                        })}
                      </p>
                    )}
                  </>
                )
              }
            >
              {t('common.fields.name')}
            </HintLabel>
            <Input
              id="inference-name"
              value={values.name}
              onChange={(event) => {
                set({ name: event.target.value })
                setNameError(undefined)
              }}
              onInvalid={(event) => {
                const { validity } = event.currentTarget
                setNameError(
                  validity.valueMissing
                    ? 'missing'
                    : validity.tooLong
                      ? 'tooLong'
                      : 'format'
                )
              }}
              aria-invalid={!!nameError || undefined}
              aria-describedby={nameError ? 'inference-name-error' : undefined}
              title={t('modelServing.services.nameFormat')}
              placeholder={t('modelServing.services.example', {
                value: 'qwen-chat',
              })}
              pattern="[a-z]([a-z0-9\-]*[a-z0-9])?"
              maxLength={maxNameLength}
              disabled={editing}
              required
            />
            {nameError && (
              <p id="inference-name-error" className="text-xs text-destructive">
                {nameError === 'missing'
                  ? t('modelServing.services.nameRequired')
                  : nameError === 'tooLong'
                    ? t('modelServing.services.nameTooLong', {
                        max: maxNameLength,
                      })
                    : t('modelServing.services.nameFormat')}
              </p>
            )}
          </div>
          <div className="space-y-2">
            <HintLabel htmlFor="inference-namespace">
              {t('common.fields.namespace')}
            </HintLabel>
            <NamespaceSelector
              id="inference-namespace"
              value={values.namespace}
              onChange={(namespace) => set({ namespace })}
              triggerClassName="sm:w-full sm:max-w-none"
              disabled={editing}
            />
          </div>
          <div className="space-y-2">
            <HintLabel htmlFor="inference-model">
              {t('modelServing.services.model')}
            </HintLabel>
            <Select
              value={values.modelId}
              onValueChange={(id) =>
                change((current, engine) =>
                  changeModel(
                    current,
                    engine,
                    id,
                    modelTypeOf(id),
                    status,
                    options
                  )
                )
              }
              disabled={editing}
            >
              <SelectTrigger id="inference-model" className="w-full">
                <SelectValue
                  placeholder={t('modelServing.services.selectModel')}
                />
              </SelectTrigger>
              <SelectContent>
                {models?.items.map((model) => (
                  <SelectItem key={model.id} value={String(model.id)}>
                    {model.name} ({t(`modelServing.modelTypes.${model.type}`)})
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {models?.items.length === 0 && (
              <p className="text-xs text-muted-foreground">
                {t('modelServing.services.noModels')}{' '}
                <Link
                  to={MODEL_SERVING_PATHS.models}
                  className="underline underline-offset-2 hover:text-foreground"
                >
                  {t('modelServing.services.openModelRegistry')}
                </Link>
              </p>
            )}
          </div>
          <div className="space-y-2">
            <HintLabel htmlFor="inference-runtime">
              {t('modelServing.services.runtime')}
            </HintLabel>
            <Select
              value={runtime}
              onValueChange={(name) =>
                change((current, engine) =>
                  changeEngine(
                    current,
                    engine,
                    engineOf(name as InferenceRuntime)
                  )
                )
              }
              disabled={editing}
            >
              <SelectTrigger id="inference-runtime" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {engines.map((item) => (
                  <SelectItem key={item.name} value={item.name}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="col-span-2 space-y-2">
            <HintLabel htmlFor="inference-image">
              {t('common.fields.image')}
            </HintLabel>
            <Input
              id="inference-image"
              value={image}
              onChange={(event) => set({ image: event.target.value })}
              required
            />
          </div>
          <ServiceModeFields
            mode={mode}
            onModeChange={(next) =>
              change((current, engine) => changeMode(current, engine, next))
            }
            blockers={{
              single: undefined,
              multi: modeBlocker('multi', modelType, status, options),
              pd: modeBlocker('pd', modelType, status, options),
            }}
            engine={engine}
            options={options}
            values={modeValues}
            onValuesChange={(next) => set({ modeValues: next })}
            gpuCountLabel={gpuCountLabel}
            service={{ image, cpu: values.cpu, memory: values.memory }}
            editing={editing}
          />
        </div>
        {editing && (
          <p className="text-xs text-muted-foreground">
            {t('modelServing.services.editReplicasHint')}
          </p>
        )}
        <FormGroup title={t('modelServing.services.sections.routing')}>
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
        </FormGroup>
        <FormGroup title={t('common.fields.resources')}>
          <div className={FIELD_GRID}>
            <div className="space-y-2">
              <HintLabel
                htmlFor="inference-gpu-type"
                hint={
                  hamiInstalled
                    ? undefined
                    : t('modelServing.services.vgpuUnavailable')
                }
              >
                {t('modelServing.services.gpuType')}
              </HintLabel>
              <Select
                value={gpuType}
                onValueChange={(next) =>
                  change((current) => changeGPUType(current, next as GPUMode))
                }
              >
                <SelectTrigger id="inference-gpu-type" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="whole">
                    {t('modelServing.services.gpuTypes.whole')}
                  </SelectItem>
                  <SelectItem value="vgpu" disabled={!hamiInstalled}>
                    {t('modelServing.services.gpuTypes.vgpu')}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            {mode !== 'pd' && (
              <div className="space-y-2">
                <HintLabel htmlFor="inference-gpu-count">
                  {gpuCountLabel}
                </HintLabel>
                <Input
                  id="inference-gpu-count"
                  type="number"
                  min={Math.max(
                    options.modes[mode].minGPUCount,
                    gpuType === 'vgpu' ? 1 : 0
                  )}
                  value={values.gpuCount}
                  onChange={(event) => set({ gpuCount: event.target.value })}
                  required
                />
              </div>
            )}
            {gpuType === 'vgpu' && (
              <>
                <div className="space-y-2">
                  <HintLabel
                    htmlFor="inference-vgpu-memory"
                    hint={t('modelServing.services.vgpuMemoryHint')}
                  >
                    {t('modelServing.services.vgpuMemory')}
                  </HintLabel>
                  <div className="flex gap-2">
                    <Input
                      id="inference-vgpu-memory"
                      type="number"
                      min={1}
                      max={
                        values.vgpuMemoryUnit === 'percentage' ? 100 : undefined
                      }
                      value={values.vgpuMemory}
                      onChange={(event) =>
                        set({ vgpuMemory: event.target.value })
                      }
                      placeholder={t('modelServing.services.example', {
                        value: values.vgpuMemoryUnit === 'mib' ? '8192' : '50',
                      })}
                    />
                    <Select
                      value={values.vgpuMemoryUnit}
                      onValueChange={(value) =>
                        set({ vgpuMemoryUnit: value as VGPUMemoryUnit })
                      }
                    >
                      <SelectTrigger
                        className="w-24 shrink-0"
                        aria-label={t('modelServing.services.vgpuMemoryUnit')}
                      >
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="mib">MiB</SelectItem>
                        <SelectItem value="percentage">%</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>
                <div className="space-y-2">
                  <HintLabel
                    htmlFor="inference-vgpu-cores"
                    hint={t('modelServing.services.vgpuCoresHint')}
                  >
                    {t('modelServing.services.vgpuCores')}
                  </HintLabel>
                  <Input
                    id="inference-vgpu-cores"
                    type="number"
                    min={1}
                    max={100}
                    value={values.vgpuCores}
                    onChange={(event) => set({ vgpuCores: event.target.value })}
                    placeholder={t('modelServing.services.example', {
                      value: '50',
                    })}
                  />
                </div>
              </>
            )}
            <div className="space-y-2">
              <HintLabel
                htmlFor="inference-cpu"
                hint={t('modelServing.services.cpuHint')}
              >
                {t('common.fields.cpu')}
              </HintLabel>
              <Input
                id="inference-cpu"
                value={values.cpu}
                onChange={(event) => set({ cpu: event.target.value })}
                placeholder={t('modelServing.services.notReserved')}
              />
            </div>
            <div className="space-y-2">
              <HintLabel
                htmlFor="inference-memory"
                hint={t('modelServing.services.memoryHint')}
              >
                {t('common.fields.memory')}
              </HintLabel>
              <Input
                id="inference-memory"
                value={values.memory}
                onChange={(event) => set({ memory: event.target.value })}
                placeholder={t('modelServing.services.notReserved')}
              />
            </div>
            {mode === 'single' && (
              <div className="col-span-2 space-y-2">
                <HintLabel
                  htmlFor="inference-node"
                  hint={t('modelServing.services.nodeHint')}
                >
                  {t('common.fields.node')}
                </HintLabel>
                <Select
                  value={values.nodeName}
                  onValueChange={(nodeName) => set({ nodeName })}
                >
                  <SelectTrigger id="inference-node" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={ANY_NODE}>
                      {t('modelServing.services.anyNode')}
                    </SelectItem>
                    {modeNodes?.map((node) => (
                      <SelectItem key={node.name} value={node.name}>
                        {node.name}
                        {node.product ? ` (${node.product})` : ''}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
            )}
          </div>
        </FormGroup>
        {/* An edit keeps the network the service was created with, which
              its detail page shows. */}
        {mode !== 'single' && !editing && (
          <FormGroup title={t('modelServing.services.sections.network')}>
            {/* Not a choice: the cluster's network decides it. */}
            <p className="text-sm text-muted-foreground">
              {status?.rdmaResource
                ? t('modelServing.services.networkRDMA', {
                    resource: status.rdmaResource,
                  })
                : t('modelServing.services.networkPlain')}
            </p>
          </FormGroup>
        )}
        <FormGroup title={t('modelServing.services.sections.engine')}>
          <div className={FIELD_GRID}>
            <ServiceEngineFields
              engine={engine}
              mode={mode}
              modelType={modelType}
              gpuCount={values.gpuCount}
              modeValues={modeValues}
              minGPUMemoryFraction={options.minGPUMemoryFraction}
              values={values}
              onValuesChange={set}
            />
          </div>
        </FormGroup>
        <Collapsible
          open={advancedOpen}
          onOpenChange={setAdvancedOpen}
          className="border-t pt-3"
        >
          <CollapsibleTrigger asChild>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="-ml-2 text-muted-foreground"
            >
              {advancedOpen ? (
                <ChevronDown className="size-4" />
              ) : (
                <ChevronRight className="size-4" />
              )}
              {t('modelServing.services.sections.advanced')}
            </Button>
          </CollapsibleTrigger>
          <CollapsibleContent className="pt-2">
            <div className={FIELD_GRID}>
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
              <ServiceSchedulingFields
                values={values.scheduling}
                onValuesChange={(scheduling) => set({ scheduling })}
              />
            </div>
          </CollapsibleContent>
        </Collapsible>
      </div>
      {/* Stays in view so the GPU total is read as the fields change. */}
      <div className="sticky bottom-0 z-10 flex flex-wrap items-center justify-between gap-x-6 gap-y-3 border-t bg-background py-3">
        {gpuSummary ?? <span />}
        <div className="flex flex-wrap items-center justify-end gap-3">
          {blockedBy && (
            <p
              id="inference-submit-reason"
              className="text-sm text-muted-foreground"
            >
              {t(blockedBy)}
            </p>
          )}
          <Button variant="ghost" asChild>
            <Link to={editing ? detailPath : MODEL_SERVING_PATHS.services}>
              {t('common.actions.cancel')}
            </Link>
          </Button>
          <Button
            type="submit"
            disabled={isSubmitting || isPreviewing || !!blockedBy}
            aria-describedby={blockedBy ? 'inference-submit-reason' : undefined}
          >
            {editing
              ? isSubmitting
                ? t('common.actions.saving')
                : t('common.actions.save')
              : isPreviewing
                ? t('modelServing.services.preview.rendering')
                : t('common.actions.create')}
          </Button>
        </div>
      </div>
      {/* Rendered outside the form element, so its buttons do not submit
          it; confirming creates the service. */}
      <ServicePreviewDialog
        preview={preview}
        mode={mode}
        onClose={() => setPreview(null)}
        onConfirm={save}
        isConfirming={isSubmitting}
        summary={gpuSummary}
      />
    </form>
  )
}

function FormGroup({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <section className="space-y-3 border-t pt-4">
      <h2 className="text-sm font-semibold">{title}</h2>
      {children}
    </section>
  )
}

// Two columns until the form is wide enough for four, so selects and
// placeholders are not cut off.
const FIELD_GRID = 'grid grid-cols-2 gap-4 @3xl/service-form:grid-cols-4'
