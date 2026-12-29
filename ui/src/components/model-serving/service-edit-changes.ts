import type { PDRole } from '@/lib/api/model-serving'

import {
  ANY_NODE,
  formatToleration,
  parseEnv,
  parseLabels,
  parseTolerations,
  routingOf,
  splitArgs,
  type PDRoleValues,
  type ServiceFormValues,
} from './service-form'

export type EditField =
  | 'image'
  | 'gpuType'
  | 'gpuCount'
  | 'groupSize'
  | 'vgpuMemory'
  | 'vgpuCores'
  | 'cpu'
  | 'memory'
  | 'nodeName'
  | 'extraArgs'
  | 'env'
  | 'nodeSelector'
  | 'tolerations'
  | 'priorityClassName'
  | 'contextLength'
  | 'maxRunningRequests'
  | 'gpuMemoryFraction'
  | 'toolCallParser'
  | 'reasoningParser'
  | 'eppImage'
  | 'proxyImage'
  | 'sidecarImage'

// A setting that differs. Settings of one value have it before and after,
// empty when unset; settings of several lines have the lines that differ.
export type EditChange = {
  field: EditField
  // Set on the settings of one PD role.
  role?: PDRole
} & ({ before: string; after: string } | { lines: LineChanges })

export interface LineChanges {
  added: string[]
  removed: string[]
  // Environment variables of another value. Only their names are given, here
  // and above, as the values may be secret.
  modified: string[]
  // Nothing above, but the lines are in another order or repeat differently.
  reordered: boolean
}

// The settings as they are submitted, so that spaces, or fields the mode or
// GPU type does not use, make no difference.
type Settings = Partial<Record<EditField, string | string[] | EnvLines>>

interface EnvLines {
  names: string[]
  values: string[]
}

const number = (value: string) =>
  value.trim() === '' ? '' : String(Number(value))

function envLines(value: string): EnvLines {
  const env = parseEnv(value)
  return {
    names: env.map((item) => item.name),
    values: env.map((item) => item.value),
  }
}

// Labels are a set, whose order means nothing.
const labelLines = (value: string) =>
  Object.entries(parseLabels(value))
    .map(([key, label]) => `${key}=${label}`)
    .sort()

const tolerationLines = (value: string) =>
  parseTolerations(value).map(formatToleration)

function serviceSettings(values: ServiceFormValues): Settings {
  const { mode, modeValues, scheduling, llmd } = values
  const vgpu = values.gpuType === 'vgpu'
  const vgpuMemory = vgpu ? number(values.vgpuMemory) : ''
  return {
    image: values.image.trim(),
    gpuType: values.gpuType,
    ...(mode !== 'pd' && { gpuCount: number(values.gpuCount) }),
    ...(mode === 'multi' && { groupSize: number(modeValues.groupSize) }),
    vgpuMemory:
      vgpuMemory &&
      `${vgpuMemory}${values.vgpuMemoryUnit === 'mib' ? ' MiB' : '%'}`,
    vgpuCores: vgpu ? number(values.vgpuCores) : '',
    cpu: values.cpu.trim(),
    memory: values.memory.trim(),
    ...(mode === 'single' && {
      nodeName: values.nodeName === ANY_NODE ? '' : values.nodeName,
    }),
    ...(routingOf(values) === 'llm-d' && {
      eppImage: llmd.eppImage.trim(),
      proxyImage: llmd.proxyImage.trim(),
      ...(mode === 'pd' && { sidecarImage: llmd.sidecarImage.trim() }),
    }),
    contextLength: number(values.contextLength),
    maxRunningRequests: number(values.maxRunningRequests),
    gpuMemoryFraction: number(values.gpuMemoryFraction),
    toolCallParser: values.toolCallParser.trim(),
    reasoningParser: values.reasoningParser.trim(),
    extraArgs: splitArgs(values.extraArgs).join(' '),
    env: envLines(values.env),
    nodeSelector: labelLines(scheduling.nodeSelector),
    tolerations: tolerationLines(scheduling.tolerations),
    priorityClassName: scheduling.priorityClassName,
  }
}

function roleSettings(values: PDRoleValues): Settings {
  return {
    groupSize: number(values.groupSize),
    gpuCount: number(values.gpuCount),
    extraArgs: splitArgs(values.extraArgs).join(' '),
    image: values.image.trim(),
    cpu: values.cpu.trim(),
    memory: values.memory.trim(),
    env: envLines(values.env),
    nodeSelector: labelLines(values.nodeSelector),
    tolerations: tolerationLines(values.tolerations),
  }
}

const without = (lines: string[], others: string[]) => [
  ...new Set(lines.filter((line) => !others.includes(line))),
]

function envChanges(before: EnvLines, after: EnvLines): LineChanges {
  // Of a repeated variable the last one counts.
  const valueOf = ({ names, values }: EnvLines, name: string) =>
    values[names.lastIndexOf(name)]
  const added = without(after.names, before.names)
  const removed = without(before.names, after.names)
  const modified = without(after.names, added).filter(
    (name) => valueOf(before, name) !== valueOf(after, name)
  )
  return {
    added,
    removed,
    modified,
    reordered: !added.length && !removed.length && !modified.length,
  }
}

function lineChanges(before: string[], after: string[]): LineChanges {
  const added = without(after, before)
  const removed = without(before, after)
  return {
    added,
    removed,
    modified: [],
    reordered: !added.length && !removed.length,
  }
}

function changesOf(
  before: Settings,
  after: Settings,
  role?: PDRole
): EditChange[] {
  return (Object.keys(after) as EditField[]).flatMap((field): EditChange[] => {
    const from = before[field] ?? ''
    const to = after[field] ?? ''
    if (JSON.stringify(from) === JSON.stringify(to)) return []
    const at = { field, ...(role && { role }) }
    if (typeof from === 'string' && typeof to === 'string')
      return [{ ...at, before: from, after: to }]
    if (Array.isArray(from) && Array.isArray(to))
      return [{ ...at, lines: lineChanges(from, to) }]
    return [{ ...at, lines: envChanges(from as EnvLines, to as EnvLines) }]
  })
}

// editChanges lists the settings an edit changes, for the edit dialog. What an
// edit cannot change, such as the mode and the replicas, is left out.
export function editChanges(
  before: ServiceFormValues,
  after: ServiceFormValues
): EditChange[] {
  return [
    ...changesOf(serviceSettings(before), serviceSettings(after)),
    ...(after.mode === 'pd'
      ? (['prefill', 'decode'] as const).flatMap((role) =>
          changesOf(
            roleSettings(before.modeValues[role]),
            roleSettings(after.modeValues[role]),
            role
          )
        )
      : []),
  ]
}
