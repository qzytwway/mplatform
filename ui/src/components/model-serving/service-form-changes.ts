import type {
  DeploymentMode,
  Engine,
  GPUMode,
  ModelServingStatus,
  ModelType,
  ServiceOptions,
} from '@/lib/api/model-serving'

import { ANY_NODE, defaultImage, type ServiceFormValues } from './service-form'
import {
  modeBlocker,
  pdRoleImagesDiffer,
  routingBlocker,
} from './service-modes'

// What else changes in the form of an Inference Service when one of its
// choices changes, and what keeps it from being submitted. A change returns
// the values after it; engine is the Engine of the values it is given.

// The image follows the default of the Engine and mode until it is edited.
function followImage(
  values: ServiceFormValues,
  engine: Engine,
  nextEngine: Engine,
  nextMode: DeploymentMode
): string {
  return values.image === defaultImage(engine, values.mode)
    ? defaultImage(nextEngine, nextMode)
    : values.image
}

export function changeMode(
  values: ServiceFormValues,
  engine: Engine,
  mode: DeploymentMode
): ServiceFormValues {
  return { ...values, mode, image: followImage(values, engine, engine, mode) }
}

// Some Engines run each PD replica on one node, so switching to one drops
// groups of several nodes. Engines name their parsers differently.
export function changeEngine(
  values: ServiceFormValues,
  engine: Engine,
  next: Engine
): ServiceFormValues {
  const { modeValues } = values
  return {
    ...values,
    runtime: next.name,
    image: followImage(values, engine, next, values.mode),
    toolCallParser: '',
    reasoningParser: '',
    modeValues: {
      ...modeValues,
      ...(next.pdSingleNode && {
        prefill: { ...modeValues.prefill, groupSize: '1' },
        decode: { ...modeValues.decode, groupSize: '1' },
      }),
    },
  }
}

// A Model that cannot run the chosen mode or routing falls back to the ones
// every Model can.
export function changeModel(
  values: ServiceFormValues,
  engine: Engine,
  modelId: string,
  modelType: ModelType | undefined,
  status: ModelServingStatus | undefined,
  options: ServiceOptions
): ServiceFormValues {
  return {
    ...values,
    modelId,
    ...(modeBlocker(values.mode, modelType, status, options) && {
      mode: 'single',
      image: followImage(values, engine, engine, 'single'),
    }),
    // Their fields are hidden; the backend rejects them.
    ...(modelType === 'embedding' && {
      toolCallParser: '',
      reasoningParser: '',
    }),
    ...(routingBlocker(modelType, status, options) && { routing: 'default' }),
  }
}

// A node serves either whole GPUs or vGPUs.
export function changeGPUType(
  values: ServiceFormValues,
  gpuType: GPUMode
): ServiceFormValues {
  return {
    ...values,
    gpuType,
    nodeName: ANY_NODE,
    ...(gpuType === 'vgpu' && Number(values.gpuCount) < 1 && { gpuCount: '1' }),
  }
}

export type FormChoice = 'model' | 'engine' | 'mode' | 'gpuType'

export type AutomaticChange =
  'mode' | 'routing' | 'parsers' | 'pdNodes' | 'node' | 'gpuCount'

// Names what the user had set that a choice changed as well. The image is left
// out, as it only follows while it is the default.
export function automaticChanges(
  before: ServiceFormValues,
  after: ServiceFormValues,
  choice: FormChoice
): AutomaticChange[] {
  const cleared = (field: 'toolCallParser' | 'reasoningParser') =>
    !!before[field] && !after[field]
  const pdNodes = ({ modeValues }: ServiceFormValues) =>
    `${modeValues.prefill.groupSize}/${modeValues.decode.groupSize}`
  const changes: Record<AutomaticChange, boolean> = {
    mode: choice !== 'mode' && before.mode !== after.mode,
    routing: before.routing !== after.routing,
    parsers: cleared('toolCallParser') || cleared('reasoningParser'),
    pdNodes: pdNodes(before) !== pdNodes(after),
    node: before.nodeName !== after.nodeName,
    gpuCount: before.gpuCount !== after.gpuCount,
  }
  return (Object.keys(changes) as AutomaticChange[]).filter(
    (key) => changes[key]
  )
}

// The backend rejects it; the PD fields say why.
export function pdRolesNeedOneImage(
  values: ServiceFormValues,
  engine: Engine
): boolean {
  return (
    values.mode === 'pd' &&
    engine.pdSameImage &&
    pdRoleImagesDiffer(values.modeValues, values.image)
  )
}

// Returns the i18n key of why the form cannot be submitted yet, shown next to
// its disabled button.
export function incompleteReason(
  values: ServiceFormValues,
  engine: Engine
): string | undefined {
  if (!values.modelId) return 'modelServing.services.incomplete.model'
  if (!values.namespace) return 'modelServing.services.incomplete.namespace'
  if (pdRolesNeedOneImage(values, engine))
    return 'modelServing.services.incomplete.roleImages'
  return undefined
}
