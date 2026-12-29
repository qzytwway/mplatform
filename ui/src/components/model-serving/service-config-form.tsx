import { useState, type FormEvent } from 'react'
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
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { HintLabel } from '@/components/form-layout'

import { ChoiceGroup } from './choice-group'
import { DeploymentModePicture } from './deployment-mode-picture'
import {
  ANY_NODE,
  requestFromFormValues,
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
import { ServiceLaunchPanel } from './service-launch-panel'
import { ServiceModeFields } from './service-mode-fields'
import { DEPLOYMENT_MODES, modeBlocker } from './service-modes'
import { ServiceMoreSettings } from './service-more-settings'
import { ServicePreviewDialog } from './service-preview-dialog'
import { SoftPanel } from './soft-panel'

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
  const { data: models, error: modelsError } = useServedModels()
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

  const modelOf = (id: string) =>
    models?.items.find((model) => String(model.id) === id)
  const modelTypeOf = (id: string): ModelType | undefined => modelOf(id)?.type
  const modelType = modelTypeOf(values.modelId)
  const modelName = modelOf(values.modelId)?.name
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
    // Fields the browser scrolls to on an error clear the sticky header and,
    // on a narrow page, the action bar.
    <form
      onSubmit={handleSubmit}
      className="@container/service-layout flex flex-col gap-4 [&_:is(input,textarea,button)]:scroll-mt-24 [&_:is(input,textarea,button)]:scroll-mb-32"
    >
      {editing && (
        <Alert className="rounded-2xl border-transparent">
          <AlertDescription className="space-y-1">
            <p>{t('modelServing.services.editWarning')}</p>
            {mode === 'pd' && <p>{t('modelServing.services.editPDWarning')}</p>}
          </AlertDescription>
        </Alert>
      )}
      <div className="grid gap-4 @4xl/service-layout:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="@container/service-form flex min-w-0 flex-col gap-4">
          <SoftPanel title={t('modelServing.services.panels.model')}>
            {/* A long list scrolls; the padding keeps focus rings whole. */}
            <div className="-m-1 max-h-64 overflow-y-auto p-1">
              <ChoiceGroup
                label={t('modelServing.services.model')}
                value={values.modelId}
                options={
                  models?.items.map((model) => ({
                    value: String(model.id),
                    label: model.name,
                    description: t(`modelServing.modelTypes.${model.type}`),
                  })) ?? []
                }
                onChange={(id) =>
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
                locked={editing}
                className="grid-cols-[repeat(auto-fill,minmax(11rem,1fr))]"
              />
            </div>
            {modelsError && (
              <p className="text-sm text-destructive">
                {translateError(modelsError, t)}
              </p>
            )}
            {models?.items.length === 0 && (
              <p className="text-sm text-muted-foreground">
                {t('modelServing.services.noModels')}{' '}
                <Link
                  to={MODEL_SERVING_PATHS.models}
                  className="underline underline-offset-2 hover:text-foreground"
                >
                  {t('modelServing.services.openModelRegistry')}
                </Link>
              </p>
            )}
            <div className="grid grid-cols-2 gap-4">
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
                  aria-describedby={
                    nameError ? 'inference-name-error' : undefined
                  }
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
                  <p
                    id="inference-name-error"
                    className="text-xs text-destructive"
                  >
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
                <HintLabel>{t('modelServing.services.runtime')}</HintLabel>
                <ChoiceGroup
                  look="segments"
                  label={t('modelServing.services.runtime')}
                  value={runtime}
                  options={engines.map((item) => ({
                    value: item.name,
                    label: item.label,
                  }))}
                  onChange={(name) =>
                    change((current, engine) =>
                      changeEngine(current, engine, engineOf(name))
                    )
                  }
                  locked={editing}
                />
              </div>
            </div>
          </SoftPanel>
          <SoftPanel title={t('modelServing.services.panels.mode')}>
            <ChoiceGroup
              label={t('modelServing.services.mode')}
              value={mode}
              options={DEPLOYMENT_MODES.map((item) => {
                const blocker = modeBlocker(item, modelType, status, options)
                return {
                  value: item,
                  label: t(`modelServing.services.modes.${item}`),
                  description: t(`modelServing.services.modeHints.${item}`),
                  picture: <DeploymentModePicture mode={item} />,
                  disabledReason: blocker && t(blocker),
                }
              })}
              onChange={(next) =>
                change((current, engine) => changeMode(current, engine, next))
              }
              locked={editing}
              className="grid-cols-3"
            />
          </SoftPanel>
          <SoftPanel title={t('modelServing.services.panels.resources')}>
            <div className="grid grid-cols-2 gap-4 @2xl/service-form:grid-cols-3">
              <div className="space-y-2">
                <HintLabel
                  hint={
                    hamiInstalled
                      ? undefined
                      : t('modelServing.services.vgpuUnavailable')
                  }
                >
                  {t('modelServing.services.gpuType')}
                </HintLabel>
                <ChoiceGroup
                  look="segments"
                  label={t('modelServing.services.gpuType')}
                  value={gpuType}
                  options={[
                    {
                      value: 'whole',
                      label: t('modelServing.services.gpuTypes.whole'),
                    },
                    {
                      value: 'vgpu',
                      label: t('modelServing.services.gpuTypes.vgpu'),
                      disabledReason: hamiInstalled
                        ? undefined
                        : t('modelServing.services.vgpuUnavailable'),
                    },
                  ]}
                  onChange={(next) =>
                    change((current) => changeGPUType(current, next))
                  }
                />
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
              <ServiceModeFields
                mode={mode}
                engine={engine}
                options={options}
                values={modeValues}
                onValuesChange={(next) => set({ modeValues: next })}
                gpuCountLabel={gpuCountLabel}
                service={{ image, cpu: values.cpu, memory: values.memory }}
                editing={editing}
              />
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
                          values.vgpuMemoryUnit === 'percentage'
                            ? 100
                            : undefined
                        }
                        value={values.vgpuMemory}
                        onChange={(event) =>
                          set({ vgpuMemory: event.target.value })
                        }
                        placeholder={t('modelServing.services.example', {
                          value:
                            values.vgpuMemoryUnit === 'mib' ? '8192' : '50',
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
                      onChange={(event) =>
                        set({ vgpuCores: event.target.value })
                      }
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
                <div className="col-span-2 space-y-2 @2xl/service-form:col-span-1">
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
            {editing && (
              <p className="text-xs text-muted-foreground">
                {t('modelServing.services.editReplicasHint')}
              </p>
            )}
          </SoftPanel>
          <ServiceMoreSettings
            values={values}
            onValuesChange={set}
            engine={engine}
            options={options}
            modelType={modelType}
            status={status}
            editing={editing}
          />
        </div>
        <ServiceLaunchPanel
          values={values}
          nodes={gpuNodes?.items}
          failed={gpuNodesFailed}
          editing={editing}
          rows={[
            {
              label: t('modelServing.services.model'),
              value: modelName ?? '—',
            },
            { label: t('modelServing.services.runtime'), value: engine.label },
            {
              label: t('modelServing.services.mode'),
              value: t(`modelServing.services.modes.${mode}`),
            },
          ]}
        >
          <div className="flex flex-wrap items-center justify-end gap-3 ">
            {blockedBy && (
              <p
                id="inference-submit-reason"
                className="text-sm text-muted-foreground @4xl/service-layout:w-full"
              >
                {t(blockedBy)}
              </p>
            )}
            <Button
              type="submit"
              className="@4xl/service-layout:flex-1"
              disabled={isSubmitting || isPreviewing || !!blockedBy}
              aria-describedby={
                blockedBy ? 'inference-submit-reason' : undefined
              }
            >
              {editing
                ? isSubmitting
                  ? t('common.actions.saving')
                  : t('common.actions.save')
                : isPreviewing
                  ? t('modelServing.services.preview.rendering')
                  : t('modelServing.services.preview.open')}
            </Button>
            <Button variant="ghost" asChild>
              <Link to={editing ? detailPath : MODEL_SERVING_PATHS.services}>
                {t('common.actions.cancel')}
              </Link>
            </Button>
          </div>
        </ServiceLaunchPanel>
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
