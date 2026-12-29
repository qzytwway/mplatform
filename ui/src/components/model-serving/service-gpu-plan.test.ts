import { VLLM_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import {
  ANY_NODE,
  DEFAULT_PD_ROLE,
  defaultFormValues,
  type ServiceModeValues,
} from './service-form'
import {
  gpuFit,
  gpuPlan,
  usesNodeLabels,
  withoutServicePods,
  withServiceReplicas,
} from './service-gpu-plan'

const modeValues = (patch: Partial<ServiceModeValues> = {}) => ({
  replicas: '2',
  groupSize: '3',
  prefill: { ...DEFAULT_PD_ROLE, replicas: '1', gpuCount: '2' },
  decode: { ...DEFAULT_PD_ROLE, replicas: '2', groupSize: '2', gpuCount: '4' },
  ...patch,
})

const node = (name: string, free: number, patch: Partial<GPUNode> = {}) => ({
  name,
  product: '',
  mode: 'whole' as const,
  capacity: 8,
  allocatable: 8,
  allocated: 8 - free,
  ready: true,
  ...patch,
})

const base = { gpuType: 'whole' as const, nodeName: ANY_NODE }

describe('gpuPlan', () => {
  it('counts replicas times GPUs per pod in single mode', () => {
    expect(
      gpuPlan({ mode: 'single', modeValues: modeValues(), gpuCount: '4' })
    ).toEqual({ total: 8, pods: 2 })
  })

  it('counts every node of a multi-node replica', () => {
    expect(
      gpuPlan({ mode: 'multi', modeValues: modeValues(), gpuCount: '2' })
    ).toEqual({ total: 12, pods: 6 })
  })

  it('adds up the PD roles', () => {
    expect(
      gpuPlan({ mode: 'pd', modeValues: modeValues(), gpuCount: '1' })
    ).toEqual({ total: 2 + 16, pods: 5 })
  })

  it('is undefined while a count is empty', () => {
    expect(
      gpuPlan({ mode: 'single', modeValues: modeValues(), gpuCount: '' })
    ).toBeUndefined()
  })
})

describe('gpuFit', () => {
  it('needs each pod on one node', () => {
    const fit = gpuFit(
      {
        ...base,
        mode: 'single',
        modeValues: modeValues({ replicas: '1' }),
        gpuCount: '2',
      },
      [node('a', 1), node('b', 1)]
    )
    expect(fit).toMatchObject({ free: 2, placeable: 0, fits: false })
  })

  it('fits pods onto the free GPUs', () => {
    const fit = gpuFit(
      {
        ...base,
        mode: 'multi',
        modeValues: modeValues({ replicas: '1', groupSize: '2' }),
        gpuCount: '4',
      },
      [node('a', 4), node('b', 8)]
    )
    expect(fit).toMatchObject({ free: 12, placeable: 2, fits: true })
  })

  it('counts a huge replica count without building one entry per pod', () => {
    const fit = gpuFit(
      {
        ...base,
        mode: 'single',
        modeValues: modeValues({ replicas: '9999999999' }),
        gpuCount: '1',
      },
      [node('a', 8)]
    )
    expect(fit).toMatchObject({ free: 8, placeable: 8, fits: false })
  })

  it('skips nodes that are not ready, of another type, or not the chosen node', () => {
    const nodes = [
      node('a', 8, { ready: false }),
      node('b', 8, { mode: 'vgpu' }),
      node('c', 8),
      node('d', 8),
    ]
    const values = {
      ...base,
      mode: 'single' as const,
      modeValues: modeValues({ replicas: '1' }),
      gpuCount: '1',
    }
    expect(gpuFit(values, nodes)?.free).toBe(16)
    expect(gpuFit({ ...values, nodeName: 'c' }, nodes)?.free).toBe(8)
  })

  it('says what a pod without room needs, and the most one node has free', () => {
    const nodes = [node('a', 3), node('b', 5)]
    const single = (replicas: string, gpuCount: string) =>
      gpuFit(
        {
          ...base,
          mode: 'single',
          modeValues: modeValues({ replicas }),
          gpuCount,
        },
        nodes
      )
    expect(single('1', '8')).toMatchObject({ mostFree: 5, unplacedNeed: 8 })
    // One pod per node, and the third has no room.
    expect(single('3', '3')).toMatchObject({
      mostFree: 5,
      mostLeft: 2,
      placeable: 2,
      unplacedNeed: 3,
    })
    expect(single('1', '4')?.unplacedNeed).toBeUndefined()
  })

  it('names the larger PD role when neither has room', () => {
    const fit = gpuFit(
      { ...base, mode: 'pd', modeValues: modeValues(), gpuCount: '1' },
      [node('a', 1)]
    )
    expect(fit).toMatchObject({ placeable: 0, unplacedNeed: 4 })
  })

  it('says how many GPUs it expects to take on each node', () => {
    const fit = gpuFit(
      {
        ...base,
        mode: 'single',
        modeValues: modeValues({ replicas: '2' }),
        gpuCount: '2',
      },
      [node('a', 8), node('b', 3), node('c', 1)]
    )
    // The fullest node that has room goes first, as in the count above.
    expect(fit?.nodes).toEqual([
      { name: 'a', product: '', allocatable: 8, allocated: 0, planned: 2 },
      { name: 'b', product: '', allocatable: 8, allocated: 5, planned: 2 },
      { name: 'c', product: '', allocatable: 8, allocated: 7, planned: 0 },
    ])
  })
})

describe('usesNodeLabels', () => {
  it('looks at the labels the mode uses', () => {
    const values = defaultFormValues(VLLM_ENGINE)
    const decode = { ...DEFAULT_PD_ROLE, nodeSelector: 'pool=decode' }
    const roles = { ...values, modeValues: { ...values.modeValues, decode } }
    expect(usesNodeLabels(values)).toBe(false)
    expect(usesNodeLabels(roles)).toBe(false)
    expect(usesNodeLabels({ ...roles, mode: 'pd' })).toBe(true)
    expect(
      usesNodeLabels({
        ...values,
        scheduling: { ...values.scheduling, nodeSelector: 'a=b' },
      })
    ).toBe(true)
  })
})

describe('withoutServicePods', () => {
  const pod = (
    name: string,
    gpus: number,
    gpuMode: 'whole' | 'vgpu' = 'whole'
  ) => ({ node: name, gpus, gpuMode })
  const fits = (gpuCount: string, nodes: GPUNode[], replicas = '1') =>
    gpuFit(
      {
        ...base,
        mode: 'single',
        modeValues: modeValues({ replicas }),
        gpuCount,
      },
      nodes
    )?.fits

  it('has room for a service that fills the node itself', () => {
    const nodes = withoutServicePods([node('a', 0)], [pod('a', 8)])
    expect(fits('8', nodes)).toBe(true)
    expect(fits('4', nodes)).toBe(true)
    expect(fits('50', nodes)).toBe(false)
  })

  it('gives back only what the service holds', () => {
    const nodes = withoutServicePods([node('a', 0)], [pod('a', 2)])
    expect(nodes[0].allocated).toBe(6)
    expect(fits('4', nodes)).toBe(false)
  })

  it('goes by the pods while a rollout is stuck on too many GPUs', () => {
    // One replica still holds 2, the other asks for 50 and has no node.
    const nodes = withoutServicePods([node('a', 4)], [pod('a', 2), pod('', 50)])
    expect(nodes[0].allocated).toBe(2)
    expect(fits('2', nodes, '2')).toBe(true)
    expect(fits('50', nodes, '2')).toBe(false)
  })

  it('gives whole GPUs back to whole GPU nodes only', () => {
    const vgpuNode = node('a', 0, { mode: 'vgpu' })
    expect(withoutServicePods([vgpuNode], [pod('a', 4)])[0].allocated).toBe(8)
    expect(
      withoutServicePods([vgpuNode], [pod('a', 4, 'vgpu')])[0].allocated
    ).toBe(4)
  })

  it('changes nothing without pods, and never frees more than is held', () => {
    expect(withoutServicePods([node('a', 3)], [])).toEqual([node('a', 3)])
    expect(withoutServicePods([node('a', 7)], [pod('a', 4)])[0].allocated).toBe(
      0
    )
  })
})

describe('withServiceReplicas', () => {
  const role = (name: string, replicas: number, restoreReplicas?: number) => ({
    name,
    replicas,
    readyReplicas: replicas,
    ready: true,
    restoreReplicas,
  })
  const values = defaultFormValues(VLLM_ENGINE)

  it('takes the replicas of each role as scaled', () => {
    expect(
      withServiceReplicas(values, {
        stopped: false,
        roles: [role('default', 3), role('router', 1)],
      }).modeValues.replicas
    ).toBe('3')
    const { prefill, decode } = withServiceReplicas(values, {
      stopped: false,
      roles: [role('prefill', 2), role('decode', 4)],
    }).modeValues
    expect([prefill.replicas, decode.replicas]).toEqual(['2', '4'])
  })

  it('takes what a stopped service starts with, if that is known', () => {
    const stopped = (restore?: number) =>
      withServiceReplicas(values, {
        stopped: true,
        roles: [role('default', 0, restore)],
      }).modeValues.replicas
    expect(stopped(5)).toBe('5')
    expect(stopped()).toBe('1')
  })
})
