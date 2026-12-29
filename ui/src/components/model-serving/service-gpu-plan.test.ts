import { describe, expect, it } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import {
  ANY_NODE,
  DEFAULT_PD_ROLE,
  type ServiceModeValues,
} from './service-form'
import { gpuFit, gpuPlan } from './service-gpu-plan'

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
