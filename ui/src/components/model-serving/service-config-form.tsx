import { useRef, useState, type FormEvent } from 'react'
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
  type InferenceRuntime,
  type InferenceServiceDetail,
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { HintLabel } from '@/components/form-layout'

import { ChoiceGroup } from './choice-group'
import { DeploymentModePicture } from './deployment-mode-picture'
import { CheckedInput } from './field-error'
import { LeaveGuard } from './leave-guard'
import { editChanges } from './service-edit-changes'
import { ServiceEditDialog } from './service-edit-dialog'
import {
  ANY_NODE,
  QUANTITY_PATTERN,
  requestFromFormValues,
  type ServiceFormValues,
  type VGPUMemoryUnit,
} from './service-form'
import {
  automaticChanges,
  changeEngine,
  changeGPUType,
  changeMode,
  changeModel,
  incompleteReason,
  type AutomaticChange,
  type FormChoice,
} from './service-form-changes'
import { withoutServicePods, withServiceReplicas } from './service-gpu-plan'
import { ServiceGPUSummary } from './service-gpu-summary'
import { ServiceLaunchPanel } from './service-launch-panel'
import { ServiceModeFields } from './service-mode-fields'
import { DEPLOYMENT_MODES, modeBlocker } from './service-modes'
import { ServiceMoreSettings } from './service-more-settings'
import { ServicePreviewDialog } from './service-preview-dialog'
import { SoftPanel } from './soft-panel'
import { SubmitError, type SubmitFailure } from './submit-error'

interface ServiceConfigFormProps {
  initial: ServiceFormValues
  // The Engine catalog and limits, whose rules the form follows.
  options: ServiceOptions
  // Editing keeps the name, namespace, model, Engine and mode, and leaves
  // replicas to scaling.
  editing?: boolean
  // The edited service as it is now, undefined while loading or after failing.
  service?: InferenceServiceDetail
  serviceFailed?: boolean
}

export function ServiceConfigForm({
  initial,
  options,
  editing = false,
  service,
  serviceFailed = false,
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
  // What the form opened with, as initial may be read again meanwhile.
  const [opened] = useState(initial)
  const changedSinceOpened = JSON.stringify(values) !== JSON.stringify(opened)
  const saved = useRef(false)
  const submitButton = useRef<HTMLButtonElement>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [isPreviewing, setIsPreviewing] = useState(false)
  const [preview, setPreview] = useState<InferenceServicePreview | null>(null)
  const [isConfirmingEdit, setIsConfirmingEdit] = useState(false)
  const [failure, setFailure] = useState<SubmitFailure>()
  // What else the last choice changed, shown under it.
  const [changed, setChanged] = useState<{
    choice: FormChoice
    changes: AutomaticChange[]
  }>()
  const set = (patch: Partial<ServiceFormValues>) =>
    setValues((current) => ({ ...current, ...patch }))
  const { mode, runtime, image, gpuType, modeValues } = values
  const engineOf = (name: InferenceRuntime) =>
    engines.find((item) => item.name === name) ?? engines[0]
  const engine = engineOf(runtime)
  const choose = (choice: FormChoice, next: ServiceFormValues) => {
    setValues(next)
    setChanged({ choice, changes: automaticChanges(values, next, choice) })
  }
  const changesOf = (choice: FormChoice) => (
    <ChangeNotice changes={changed?.choice === choice ? changed.changes : []} />
  )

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
  // What the GPUs are estimated from. An edited service hands its own to its
  // new pods, so they count as free.
  const planned = service ? withServiceReplicas(values, service) : values
  const freeNodes = editing
    ? service && gpuNodes && withoutServicePods(gpuNodes.items, service.pods)
    : gpuNodes?.items
  const changes = editing ? editChanges(opened, values) : []

  const save = async () => {
    if (!currentCluster) return
    setIsSubmitting(true)
    setFailure(undefined)
    try {
      const request = requestFromFormValues(values)
      if (editing) {
        await updateInferenceService(
          currentCluster,
          values.namespace,
          values.name,
          request
        )
        toast.success(
          changes.length === 0
            ? t('modelServing.services.messages.resubmitted')
            : service?.stopped
              ? t('modelServing.services.messages.updatedStopped')
              : t('modelServing.services.messages.updated')
        )
      } else {
        await createInferenceService(currentCluster, request)
        toast.success(t('modelServing.services.messages.created'))
      }
      saved.current = true
      await refreshAfter('inferenceService')
      navigate(detailPath)
    } catch (err) {
      setFailure({
        action: editing ? 'save' : 'create',
        message: translateError(err, t),
      })
    } finally {
      setIsSubmitting(false)
    }
  }

  // A dialog confirms both: a new service is shown before it is created, and
  // an edit with what it does before it is saved.
  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (!currentCluster) return
    if (editing) {
      setFailure(undefined)
      setIsConfirmingEdit(true)
      return
    }
    setIsPreviewing(true)
    setFailure(undefined)
    try {
      setPreview(
        await previewInferenceService(
          currentCluster,
          requestFromFormValues(values)
        )
      )
    } catch (err) {
      setFailure({ action: 'preview', message: translateError(err, t) })
    } finally {
      setIsPreviewing(false)
    }
  }

  return (
    <form
      onSubmit={handleSubmit}
      className="@container/service-layout flex flex-col gap-4"
    >
      {editing && (
        <Alert className="rounded-2xl border-transparent">
          <AlertDescription className="space-y-1">
            <p>{t('modelServing.services.editWarning')}</p>
            {mode === 'pd' && <p>{t('modelServing.services.editPDWarning')}</p>}
          </AlertDescription>
        </Alert>
      )}
      {/* Fields the page scrolls to clear the sticky header with their error
          and, on a narrow page, the action bar at its tallest. */}
      <div className="grid gap-4 @4xl/service-layout:grid-cols-[minmax(0,1fr)_20rem] [&_:is(input,textarea,button)]:scroll-mt-24 [&_:is(input,textarea,button)]:scroll-mb-72 @4xl/service-layout:[&_:is(input,textarea,button)]:scroll-mb-32">
        <div className="@container/service-form flex min-w-0 flex-col gap-4">
          <SoftPanel title={t('modelServing.services.panels.model')}>
            {/* A long list scrolls; the padding keeps focus rings whole. */}
            <div>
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
                    choose(
                      'model',
                      changeModel(
                        values,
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
              {changesOf('model')}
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
                <CheckedInput
                  id="inference-name"
                  value={values.name}
                  onChange={(event) => set({ name: event.target.value })}
                  formatRule={t('modelServing.services.nameFormat')}
                  placeholder={t('modelServing.services.example', {
                    value: 'qwen-chat',
                  })}
                  pattern="[a-z]([a-z0-9\-]*[a-z0-9])?"
                  maxLength={maxNameLength}
                  disabled={editing}
                  required
                />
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
                    choose(
                      'engine',
                      changeEngine(values, engine, engineOf(name))
                    )
                  }
                  locked={editing}
                />
                <div className="text-xs">
                  <p className="text-muted-foreground">
                    {t(`modelServing.services.engineHints.${runtime}`)}
                  </p>
                  {changesOf('engine')}
                </div>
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
                choose('mode', changeMode(values, engine, next))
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
                <div>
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
                      choose('gpuType', changeGPUType(values, next))
                    }
                  />
                  {changesOf('gpuType')}
                </div>
              </div>
              {mode !== 'pd' && (
                <div className="space-y-2">
                  <HintLabel htmlFor="inference-gpu-count">
                    {gpuCountLabel}
                  </HintLabel>
                  <CheckedInput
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
                    <CheckedInput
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
                      addon={
                        <Select
                          value={values.vgpuMemoryUnit}
                          onValueChange={(value) =>
                            set({ vgpuMemoryUnit: value as VGPUMemoryUnit })
                          }
                        >
                          <SelectTrigger
                            className="w-24 shrink-0"
                            aria-label={t(
                              'modelServing.services.vgpuMemoryUnit'
                            )}
                          >
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectItem value="mib">MiB</SelectItem>
                            <SelectItem value="percentage">%</SelectItem>
                          </SelectContent>
                        </Select>
                      }
                    />
                  </div>
                  <div className="space-y-2">
                    <HintLabel
                      htmlFor="inference-vgpu-cores"
                      hint={t('modelServing.services.vgpuCoresHint')}
                    >
                      {t('modelServing.services.vgpuCores')}
                    </HintLabel>
                    <CheckedInput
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
                <CheckedInput
                  id="inference-cpu"
                  value={values.cpu}
                  onChange={(event) => set({ cpu: event.target.value })}
                  pattern={QUANTITY_PATTERN}
                  formatRule={t('modelServing.services.fieldErrors.cpu')}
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
                <CheckedInput
                  id="inference-memory"
                  value={values.memory}
                  onChange={(event) => set({ memory: event.target.value })}
                  pattern={QUANTITY_PATTERN}
                  formatRule={t('modelServing.services.fieldErrors.memory')}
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
          values={planned}
          nodes={freeNodes}
          failed={gpuNodesFailed}
          serviceFailed={serviceFailed}
          editing={editing}
          stopped={service?.stopped}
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
          <div className="flex flex-wrap items-center justify-end gap-3">
            {/* The open dialog shows it instead. */}
            {failure && !preview && !isConfirmingEdit && (
              <SubmitError failure={failure} />
            )}
            {blockedBy && (
              <p
                id="inference-submit-reason"
                className="text-sm text-muted-foreground @4xl/service-layout:w-full"
              >
                {t(blockedBy)}
              </p>
            )}
            <Button
              ref={submitButton}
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
        failure={failure}
        summary={
          <ServiceGPUSummary
            values={planned}
            nodes={freeNodes}
            failed={gpuNodesFailed}
          />
        }
        openedBy={submitButton}
      />
      <ServiceEditDialog
        open={isConfirmingEdit}
        values={planned}
        changes={changes}
        nodes={freeNodes}
        nodesFailed={gpuNodesFailed}
        service={service}
        serviceFailed={serviceFailed}
        onClose={() => setIsConfirmingEdit(false)}
        onConfirm={save}
        isConfirming={isSubmitting}
        failure={failure}
        openedBy={submitButton}
      />
      <LeaveGuard changed={changedSinceOpened} saved={saved} />
    </form>
  )
}

// ChangeNotice stays in the page while empty, so that screen readers announce
// what appears in it.
function ChangeNotice({ changes }: { changes: AutomaticChange[] }) {
  const { t } = useTranslation()
  return (
    <div aria-live="polite" className="text-xs">
      {changes.map((change) => (
        <p key={change} className="pt-2">
          {t(`modelServing.services.changed.${change}`)}
        </p>
      ))}
    </div>
  )
}
