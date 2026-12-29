import type { GPUMode, GPUNode } from '@/lib/api/model-serving'

import { ANY_NODE, type ServiceFormValues } from './service-form'

// A set of pods that each ask for the same number of GPUs.
interface PodGroup {
  pods: number
  gpusPerPod: number
}

export interface GPUPlan {
  // GPUs (or vGPUs) the service asks for in all.
  total: number
  pods: number
}

export interface GPUNodeFit {
  name: string
  product: string
  allocatable: number
  allocated: number
  // GPUs the service is expected to take here.
  planned: number
}

export interface GPUFit {
  // GPUs free on the nodes the pods may run on.
  free: number
  // Pods that fit on those nodes, one after another, largest first.
  placeable: number
  fits: boolean
  // The most GPUs free on one node before any pod is placed.
  mostFree: number
  // GPUs the largest pod without room needs, if any has none.
  unplacedNeed?: number
  // The nodes the pods may run on, in the order given.
  nodes: GPUNodeFit[]
}

const count = (value: string) => {
  const n = Number(value)
  return value.trim() !== '' && Number.isInteger(n) && n >= 0 ? n : undefined
}

function podGroups(
  values: Pick<ServiceFormValues, 'mode' | 'modeValues' | 'gpuCount'>
): PodGroup[] | undefined {
  const { mode, modeValues } = values
  const group = (replicas: string, groupSize: string, gpus: string) => {
    const r = count(replicas)
    const g = count(groupSize)
    const p = count(gpus)
    return r === undefined || g === undefined || p === undefined
      ? undefined
      : { pods: r * g, gpusPerPod: p }
  }
  const groups =
    mode === 'pd'
      ? (['prefill', 'decode'] as const).map((role) =>
          group(
            modeValues[role].replicas,
            modeValues[role].groupSize,
            modeValues[role].gpuCount
          )
        )
      : [
          group(
            modeValues.replicas,
            mode === 'multi' ? modeValues.groupSize : '1',
            values.gpuCount
          ),
        ]
  return groups.every((item) => item !== undefined)
    ? (groups as PodGroup[])
    : undefined
}

// gpuPlan counts the GPUs a service asks for, or is undefined while a count
// it needs is empty or not a whole number.
export function gpuPlan(
  values: Pick<ServiceFormValues, 'mode' | 'modeValues' | 'gpuCount'>
): GPUPlan | undefined {
  const groups = podGroups(values)
  if (!groups) return undefined
  return groups.reduce(
    (plan, { pods, gpusPerPod }) => ({
      total: plan.total + pods * gpusPerPod,
      pods: plan.pods + pods,
    }),
    { total: 0, pods: 0 }
  )
}

// gpuFit estimates whether the pods fit the free GPUs of ready nodes of the
// GPU type (and the chosen node). A pod needs all its GPUs on one node, so
// two nodes with one free GPU each do not fit a two-GPU pod.
// shortcut: ignores node selectors, tolerations, vGPU memory and cores, CPU
// and memory; an estimate to warn with, never to block on.
export function gpuFit(
  values: Pick<
    ServiceFormValues,
    'mode' | 'modeValues' | 'gpuCount' | 'gpuType' | 'nodeName'
  >,
  nodes: GPUNode[]
): GPUFit | undefined {
  const groups = podGroups(values)
  if (!groups) return undefined
  const fits = candidateNodes(values, nodes).map(
    ({ name, product, allocatable, allocated }) => ({
      name,
      product,
      allocatable,
      allocated,
      planned: 0,
    })
  )
  const freeOn = (node: GPUNodeFit) =>
    Math.max(0, node.allocatable - node.allocated - node.planned)
  const totalFree = fits.reduce((sum, node) => sum + freeOn(node), 0)
  const mostFree = Math.max(0, ...fits.map(freeOn))
  // Larger pods first, each group filling the fullest nodes first, counted
  // per node rather than per pod so a huge replica count stays cheap.
  const fullestFirst = [...fits].sort((a, b) => freeOn(a) - freeOn(b))
  let placeable = 0
  let pods = 0
  let unplacedNeed: number | undefined
  for (const { pods: count, gpusPerPod: need } of [...groups].sort(
    (a, b) => b.gpusPerPod - a.gpusPerPod
  )) {
    pods += count
    if (need === 0) {
      placeable += count
      continue
    }
    let remaining = count
    for (const node of fullestFirst) {
      const placed = Math.min(remaining, Math.floor(freeOn(node) / need))
      node.planned += placed * need
      remaining -= placed
    }
    placeable += count - remaining
    if (remaining > 0) unplacedNeed ??= need
  }
  return {
    free: totalFree,
    placeable,
    fits: placeable === pods,
    mostFree,
    unplacedNeed,
    nodes: fits,
  }
}

function candidateNodes(
  values: {
    mode: ServiceFormValues['mode']
    gpuType: GPUMode
    nodeName: string
  },
  nodes: GPUNode[]
) {
  const pinned =
    values.mode === 'single' && values.nodeName !== ANY_NODE
      ? values.nodeName
      : undefined
  return nodes.filter(
    (node) =>
      node.ready &&
      node.mode === values.gpuType &&
      (!pinned || node.name === pinned)
  )
}
