/// <reference types="@testing-library/jest-dom" />
import { createRef } from 'react'
import { VLLM_ENGINE } from '@/test/engines'
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type {
  GPUNode,
  InferenceServiceDetail,
  InferenceServiceRole,
} from '@/lib/api/model-serving'

import type { EditChange } from './service-edit-changes'
import { ServiceEditDialog } from './service-edit-dialog'
import { defaultFormValues } from './service-form'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const node = (free: number): GPUNode => ({
  name: 'gpu-a',
  product: '',
  mode: 'whole',
  capacity: 8,
  allocatable: 8,
  allocated: 8 - free,
  ready: true,
})

const values = defaultFormValues(VLLM_ENGINE)
const pdValues = { ...values, mode: 'pd' as const }
const cpuChange: EditChange = { field: 'cpu', before: '', after: '8' }

const role = (name: string, replicas: number, readyReplicas = replicas) => ({
  name,
  replicas,
  readyReplicas,
  ready: readyReplicas >= replicas,
})
const service = (
  roles: InferenceServiceRole[],
  patch: Partial<InferenceServiceDetail> = {}
) =>
  ({
    stopped: false,
    published: false,
    roles,
    ...patch,
  }) as InferenceServiceDetail
const one = [role('default', 1)]
const three = [role('default', 3), role('router', 1)]

const onConfirm = vi.fn()
const text = (key: string) =>
  screen.queryByText(`modelServing.services.editConfirm.${key}`)
const confirm = () =>
  screen.getByRole('button', {
    name: 'modelServing.services.editConfirm.confirm',
  })

function renderDialog(
  props: Partial<Parameters<typeof ServiceEditDialog>[0]> = {}
) {
  render(
    <ServiceEditDialog
      open
      values={values}
      changes={[cpuChange]}
      nodes={[node(8)]}
      nodesFailed={false}
      service={service(one)}
      serviceFailed={false}
      onClose={vi.fn()}
      onConfirm={onConfirm}
      isConfirming={false}
      openedBy={createRef<HTMLButtonElement>()}
      {...props}
    />
  )
}

describe('ServiceEditDialog', () => {
  it('says a service of one replica is interrupted', () => {
    renderDialog()
    expect(text('interrupts')).toBeVisible()
    expect(text('published')).not.toBeInTheDocument()
    expect(confirm()).toHaveClass('bg-destructive')
  })

  it('says callers are affected when it is published', () => {
    renderDialog({ service: service(one, { published: true }) })
    expect(text('published')).toBeVisible()
  })

  it('says several replicas are replaced one by one', () => {
    renderDialog({ service: service(three, { published: true }) })
    expect(text('rolling')).toBeVisible()
    expect(text('interrupts')).not.toBeInTheDocument()
    expect(text('published')).not.toBeInTheDocument()
    expect(confirm()).not.toHaveClass('bg-destructive')
  })

  it('warns when no more than one of several replicas is ready', () => {
    renderDialog({
      service: service([role('default', 2, 1)], { published: true }),
    })
    expect(text('atRisk')).toBeVisible()
    expect(text('published')).toBeVisible()
    expect(text('rolling')).not.toBeInTheDocument()
    expect(confirm()).toHaveClass('bg-destructive')
  })

  it('names the PD role that is interrupted', () => {
    renderDialog({
      values: pdValues,
      service: service([role('prefill', 1), role('decode', 3)]),
    })
    const lines = screen.getAllByText((content) =>
      content.includes('editConfirm.interrupts')
    )
    expect(lines).toHaveLength(1)
    expect(lines[0]).toHaveTextContent('modelServing.roles.prefill')
    expect(text('pdVersions')).toBeVisible()
  })

  it('says a stopped service changes once it is started', () => {
    renderDialog({
      service: service([role('default', 0)], {
        stopped: true,
        published: true,
      }),
      nodes: [node(0)],
    })
    expect(text('stopped')).toBeVisible()
    expect(
      screen.getByText('modelServing.services.gpuSummary.whenStarted')
    ).toBeVisible()
    for (const key of ['interrupts', 'atRisk', 'published', 'noRoom.down'])
      expect(text(key)).not.toBeInTheDocument()
  })

  it('does not guess the effect on a service it could not read', () => {
    renderDialog({ service: undefined, serviceFailed: true, nodes: undefined })
    expect(text('unknown')).toBeVisible()
    expect(
      screen.getByText('modelServing.services.gpuSummary.unknownService')
    ).toBeVisible()
    for (const key of ['interrupts', 'rolling', 'stopped'])
      expect(text(key)).not.toBeInTheDocument()
    expect(confirm()).toHaveClass('bg-destructive')
  })

  it.each([
    ['one replica', values, one, 'down'],
    ['several replicas', values, three, 'rolling'],
    ['one ready replica', values, [role('default', 2, 1)], 'partway'],
    ['PD', pdValues, [role('prefill', 2), role('decode', 2)], 'partway'],
  ])('warns without room for %s, and still saves', (_, edited, roles, key) => {
    onConfirm.mockClear()
    renderDialog({ values: edited, service: service(roles), nodes: [node(0)] })
    expect(text(`noRoom.${key}`)).toBeVisible()
    expect(confirm()).toHaveClass('bg-destructive')
    fireEvent.click(confirm())
    expect(onConfirm).toHaveBeenCalledOnce()
  })

  it('still saves when the GPU nodes could not be read', () => {
    renderDialog({ nodes: undefined, nodesFailed: true })
    expect(
      screen.getByText('modelServing.services.gpuSummary.unknown')
    ).toBeVisible()
    expect(confirm()).toBeEnabled()
  })

  it('warns of nothing when nothing was changed', () => {
    renderDialog({ changes: [], nodes: [node(0)] })
    expect(text('unchanged')).toBeVisible()
    for (const key of ['changes', 'interrupts', 'noRoom.down'])
      expect(text(key)).not.toBeInTheDocument()
    expect(confirm()).not.toHaveClass('bg-destructive')
  })

  it('lists the changes, with what the form calls an empty setting', () => {
    renderDialog({
      changes: [
        { field: 'cpu', before: '', after: '8' },
        { field: 'cpu', role: 'decode', before: '4', after: '' },
        {
          field: 'env',
          lines: {
            added: ['NEW'],
            removed: [],
            modified: ['TOKEN'],
            reordered: false,
          },
        },
      ],
    })
    expect(screen.getByText('modelServing.services.notReserved')).toBeVisible()
    expect(
      screen.getByText('modelServing.services.inheritService')
    ).toBeVisible()
    expect(screen.getByText('NEW')).toBeVisible()
    expect(screen.getByText('TOKEN')).toBeVisible()
    expect(text('lines.modified')).toBeVisible()
  })
})
