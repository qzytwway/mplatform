import { SGLANG_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { DeploymentMode } from '@/lib/api/model-serving'

import { editChanges } from './service-edit-changes'
import {
  defaultFormValues,
  requestFromFormValues,
  type ServiceFormValues,
} from './service-form'

const values = (patch: Partial<ServiceFormValues> = {}): ServiceFormValues => ({
  ...defaultFormValues(SGLANG_ENGINE),
  name: 'qwen',
  modelId: '1',
  ...patch,
})
const scheduling = (patch: Partial<ServiceFormValues['scheduling']>) =>
  values({ scheduling: { ...values().scheduling, ...patch } })

const noLines = { added: [], removed: [], modified: [], reordered: false }

describe('editChanges', () => {
  it('gives a setting before and after, empty when unset', () => {
    expect(
      editChanges(
        values({ gpuCount: '2' }),
        values({ gpuCount: '50', cpu: '8', nodeName: 'gpu-a' })
      )
    ).toEqual([
      { field: 'gpuCount', before: '2', after: '50' },
      { field: 'cpu', before: '', after: '8' },
      { field: 'nodeName', before: '', after: 'gpu-a' },
    ])
  })

  it('is empty when a change is undone or only adds spaces', () => {
    expect(editChanges(values(), values())).toEqual([])
    expect(
      editChanges(
        values({ extraArgs: '--a 1', env: 'A=1', cpu: '8' }),
        values({ extraArgs: ' --a   1 ', env: '\nA=1\n', cpu: '8 ' })
      )
    ).toEqual([])
  })

  it('names environment variables without their values', () => {
    const changes = editChanges(
      values({ env: 'KEEP=same\nTOKEN=old-secret\nGONE=gone-secret' }),
      values({ env: 'KEEP=same\nTOKEN=new-secret\nNEW=fresh-secret' })
    )
    expect(changes).toEqual([
      {
        field: 'env',
        lines: {
          ...noLines,
          added: ['NEW'],
          removed: ['GONE'],
          modified: ['TOKEN'],
        },
      },
    ])
    expect(JSON.stringify(changes)).not.toMatch(/secret|same/)
  })

  it('says when environment variables only changed their order', () => {
    expect(
      editChanges(values({ env: 'A=1\nB=2' }), values({ env: 'B=2\nA=1' }))
    ).toEqual([{ field: 'env', lines: { ...noLines, reordered: true } }])
  })

  it('gives the lines of labels and tolerations that differ', () => {
    expect(
      editChanges(
        scheduling({ nodeSelector: 'a=1\nb=2', tolerations: 'x:NoSchedule' }),
        scheduling({ nodeSelector: 'b=2\na=3', tolerations: '' })
      )
    ).toEqual([
      {
        field: 'nodeSelector',
        lines: { ...noLines, added: ['a=3'], removed: ['a=1'] },
      },
      {
        field: 'tolerations',
        lines: { ...noLines, removed: ['x:NoSchedule'] },
      },
    ])
    // Labels in another order select the same nodes.
    expect(
      editChanges(
        scheduling({ nodeSelector: 'a=1\nb=2' }),
        scheduling({ nodeSelector: 'b=2\na=1' })
      )
    ).toEqual([])
  })

  it('tells the PD roles apart', () => {
    const before = values({ mode: 'pd' })
    const { modeValues } = before
    expect(
      editChanges(before, {
        ...before,
        modeValues: {
          ...modeValues,
          prefill: { ...modeValues.prefill, gpuCount: '4' },
          decode: { ...modeValues.decode, env: 'A=1' },
        },
      })
    ).toEqual([
      { field: 'gpuCount', role: 'prefill', before: '1', after: '4' },
      { field: 'env', role: 'decode', lines: { ...noLines, added: ['A'] } },
    ])
  })

  it('gives vGPU memory its unit, and drops it with whole GPUs', () => {
    const vgpu = values({ gpuType: 'vgpu', vgpuMemory: '50' })
    expect(
      editChanges(vgpu, { ...vgpu, vgpuMemoryUnit: 'percentage' })
    ).toEqual([{ field: 'vgpuMemory', before: '50 MiB', after: '50%' }])
    expect(editChanges(vgpu, { ...vgpu, gpuType: 'whole' })).toEqual([
      { field: 'gpuType', before: 'vgpu', after: 'whole' },
      { field: 'vgpuMemory', before: '50 MiB', after: '' },
    ])
  })
})

// The settings an edit cannot change.
const LOCKED = ['name', 'namespace', 'modelId', 'runtime', 'mode', 'routing']

type Tree = { [key: string]: string | Tree }

// The path of every value of the form, those added later included.
const paths = (tree: Tree, parent: string[] = []): string[][] =>
  Object.entries(tree).flatMap(([key, value]) =>
    typeof value === 'string'
      ? [[...parent, key]]
      : paths(value, [...parent, key])
  )

const change = (tree: Tree, [key, ...rest]: string[]): Tree => {
  const value = tree[key]
  if (typeof value !== 'string') return { ...tree, [key]: change(value, rest) }
  const other: Record<string, string> = {
    gpuType: 'whole',
    vgpuMemoryUnit: 'percentage',
  }
  return { ...tree, [key]: other[key] ?? '7' }
}

describe.each<DeploymentMode>(['single', 'multi', 'pd'])(
  'editChanges of every setting in %s mode',
  (mode) => {
    const before = values({
      mode,
      routing: 'llm-d',
      gpuType: 'vgpu',
      vgpuMemory: '50',
    })
    const tree = before as unknown as Tree

    it.each(
      paths(tree)
        .filter(([key]) => !LOCKED.includes(key))
        .filter((path) => path.at(-1) !== 'replicas')
        .map((path) => [path.join('.'), path] as const)
    )('lists %s exactly when it is submitted differently', (_, path) => {
      const after = change(tree, path) as unknown as ServiceFormValues
      const submitted = (item: ServiceFormValues) =>
        JSON.stringify(requestFromFormValues(item))
      expect(editChanges(before, after).length > 0).toBe(
        submitted(before) !== submitted(after)
      )
    })
  }
)
