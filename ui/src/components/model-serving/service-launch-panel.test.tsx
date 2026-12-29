/// <reference types="@testing-library/jest-dom" />
import { VLLM_ENGINE } from '@/test/engines'
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import { defaultFormValues } from './service-form'
import { ServiceLaunchPanel } from './service-launch-panel'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: object) =>
      options ? `${key} ${JSON.stringify(options)}` : key,
  }),
}))

const node = (
  name: string,
  free: number,
  patch: Partial<GPUNode> = {}
): GPUNode => ({
  name,
  product: '',
  mode: 'whole',
  capacity: 8,
  allocatable: 8,
  allocated: 8 - free,
  ready: true,
  ...patch,
})

const values = { ...defaultFormValues(VLLM_ENGINE), gpuCount: '2' }
const summary = (key: string) => `modelServing.services.gpuSummary.${key}`
const nodeLabel = (counts: object) =>
  `${summary('nodeUse')} ${JSON.stringify(counts)}`

function renderPanel(
  props: Partial<Parameters<typeof ServiceLaunchPanel>[0]> = {}
) {
  render(
    <ServiceLaunchPanel values={values} nodes={undefined} rows={[]} {...props}>
      <button type="submit">go</button>
    </ServiceLaunchPanel>
  )
}

describe('ServiceLaunchPanel', () => {
  it('shows what the service is expected to take on each node', () => {
    renderPanel({ nodes: [node('a', 8), node('b', 3)] })

    expect(screen.getByText('2')).toBeInTheDocument()
    expect(
      screen.getByText(`${summary('fits')} {"unit":"GPU"}`)
    ).toBeInTheDocument()
    expect(screen.getByText(summary('estimate'))).toBeInTheDocument()
    expect(
      screen.getByRole('img', {
        name: nodeLabel({ node: 'b', allocated: 5, planned: 2, free: 1 }),
      })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('img', {
        name: nodeLabel({ node: 'a', allocated: 0, planned: 0, free: 8 }),
      })
    ).toBeInTheDocument()
  })

  it('warns when the pods do not fit, and still offers the actions', () => {
    renderPanel({ nodes: [node('a', 1)] })

    expect(
      screen.getByText((text) => text.startsWith(summary('noneFit')))
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'go' })).toBeEnabled()
  })

  it('says when the nodes could not be read, without a map', () => {
    renderPanel({ failed: true })

    expect(screen.getByText(summary('unknown'))).toBeInTheDocument()
    expect(screen.queryByText(summary('estimate'))).not.toBeInTheDocument()
  })

  it('shows the nodes it uses first and counts the rest', () => {
    renderPanel({
      nodes: [
        ...['a', 'b', 'c', 'd', 'e'].map((name) => node(name, 8)),
        node('used', 2),
      ],
    })

    const maps = screen.getAllByRole('img')
    expect(maps).toHaveLength(4)
    expect(maps[0]).toHaveAccessibleName(
      nodeLabel({ node: 'used', allocated: 6, planned: 2, free: 0 })
    )
    expect(
      screen.getByText(`${summary('moreNodes')} {"count":2}`)
    ).toBeInTheDocument()
  })

  it('draws a node of many vGPUs as one bar', () => {
    renderPanel({
      values: { ...values, gpuType: 'vgpu' },
      nodes: [node('a', 60, { mode: 'vgpu', allocatable: 80, allocated: 20 })],
    })

    expect(screen.getByText(summary('vgpuTotal'))).toBeInTheDocument()
    // Taken, planned and free, not 80 squares.
    expect(screen.getByRole('img').children).toHaveLength(3)
  })

  it('says what others hold when a service is edited', () => {
    renderPanel({ editing: true, nodes: [node('a', 8)] })

    expect(screen.getByText(summary('total'))).toBeInTheDocument()
    expect(screen.getByText(summary('takenByOthers'))).toBeInTheDocument()
    expect(screen.queryByText(summary('taken'))).not.toBeInTheDocument()
    expect(
      screen.getByRole('img', {
        name: `${summary('nodeUseByOthers')} ${JSON.stringify({ node: 'a', allocated: 0, planned: 2, free: 6 })}`,
      })
    ).toBeInTheDocument()
    expect(screen.queryByText(summary('whenStarted'))).not.toBeInTheDocument()
  })

  it('says a stopped service needs the GPUs once it is started', () => {
    renderPanel({ editing: true, stopped: true, nodes: [node('a', 1)] })

    expect(screen.getByText(summary('whenStarted'))).toBeInTheDocument()
    expect(
      screen.getByText((text) => text.startsWith(summary('noneFit')))
    ).toBeInTheDocument()
  })
})
