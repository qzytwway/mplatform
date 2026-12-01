import type {
  DeploymentMode,
  Engine,
  GPUMode,
  ModelServingStatus,
  ModelType,
  ServiceOptions,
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

// Whether the chosen RDMA mode is one the Deployment Mode may not use, which
// the backend rejects: PD disaggregation on the host network, as llm-d routes
// it. The routing fields say why. A mode without RDMA hides the choice.
export function rdmaModeNotAllowed(
  values: ServiceFormValues,
  options: Pick<ServiceOptions, 'modes'>
): boolean {
  const { rdma } = values.networkValues
  const { rdmaModes } = options.modes[values.mode]
  return rdma !== 'none' && rdmaModes.length > 0 && !rdmaModes.includes(rdma)
}

export function isIncomplete(
  values: ServiceFormValues,
  engine: Engine,
  options: Pick<ServiceOptions, 'modes'>
): boolean {
  return (
    !values.modelId ||
    !values.namespace ||
    pdRolesNeedOneImage(values, engine) ||
    rdmaModeNotAllowed(values, options)
  )
}
