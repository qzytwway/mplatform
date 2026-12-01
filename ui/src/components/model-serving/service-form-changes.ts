import type {
  DeploymentMode,
  Engine,
  GPUMode,
  ModelServingStatus,
  ModelType,
} from '@/lib/api/model-serving'

import {
  ANY_NODE,
  defaultImage,
  defaultTransferBackend,
  type NetworkValues,
  type ServiceFormValues,
} from './service-form'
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
      transferBackend: defaultTransferBackend(next, values.networkValues.rdma),
      ...(next.pdSingleNode && {
        prefill: { ...modeValues.prefill, groupSize: '1' },
        decode: { ...modeValues.decode, groupSize: '1' },
      }),
    },
  }
}

// The transfer backend follows RDMA being turned on or off, unless another
// one than the default was chosen.
export function changeNetwork(
  values: ServiceFormValues,
  engine: Engine,
  networkValues: NetworkValues
): ServiceFormValues {
  const { modeValues } = values
  const followsRDMA =
    modeValues.transferBackend ===
    defaultTransferBackend(engine, values.networkValues.rdma)
  return {
    ...values,
    networkValues,
    ...(followsRDMA && {
      modeValues: {
        ...modeValues,
        transferBackend: defaultTransferBackend(engine, networkValues.rdma),
      },
    }),
  }
}

// A Model that cannot run the chosen mode or routing falls back to the ones
// every Model can.
export function changeModel(
  values: ServiceFormValues,
  engine: Engine,
  modelId: string,
  modelType: ModelType | undefined,
  status: ModelServingStatus | undefined
): ServiceFormValues {
  return {
    ...values,
    modelId,
    ...(modeBlocker(values.mode, modelType, status) && {
      mode: 'single',
      image: followImage(values, engine, engine, 'single'),
    }),
    // Their fields are hidden; the backend rejects them.
    ...(modelType === 'embedding' && {
      toolCallParser: '',
      reasoningParser: '',
    }),
    ...(routingBlocker(modelType, status) && { routing: 'default' }),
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

// The backend rejects it; the routing fields say why.
export function llmdOnHostNetwork(values: ServiceFormValues): boolean {
  return (
    values.mode === 'pd' &&
    values.routing === 'llm-d' &&
    values.networkValues.rdma === 'host'
  )
}

export function isIncomplete(
  values: ServiceFormValues,
  engine: Engine
): boolean {
  return (
    !values.modelId ||
    !values.namespace ||
    pdRolesNeedOneImage(values, engine) ||
    llmdOnHostNetwork(values)
  )
}
