/// <reference types="@testing-library/jest-dom" />
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import { WorkbenchGPUNodes } from './workbench-gpu-nodes'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      values ? `${key} ${JSON.stringify(values)}` : key,
  }),
}))

const text = (key: string, values?: object) =>
  `modelServing.workbench.${key}${values ? ` ${JSON.stringify(values)}` : ''}`

const node = (name: string, patch: Partial<GPUNode> = {}): GPUNode => ({
  name,
  product: 'H100',
  mode: 'whole',
  capacity: 8,
  allocatable: 8,
  allocated: 6,
  ready: true,
  ...patch,
})

function renderNodes(nodes: GPUNode[], error: unknown = null) {
  render(
    <MemoryRouter>
      <WorkbenchGPUNodes nodes={nodes} loading={false} error={error} />
    </MemoryRouter>
  )
}

describe('WorkbenchGPUNodes', () => {
  it('lists nodes that are not ready first and counts their idle GPUs as unavailable', () => {
    renderNodes([node('a'), node('b', { ready: false, allocated: 0 })])

    expect(
      screen.getAllByRole('img').map((map) => map.getAttribute('aria-label'))
    ).toEqual([
      text('gpuNodeUse', { node: 'b', allocated: 0, free: 0, unavailable: 8 }),
      text('gpuNodeUse', { node: 'a', allocated: 6, free: 2, unavailable: 0 }),
    ])
    expect(screen.getByText('6 / 16')).toBeVisible()
    expect(screen.getByText('38%')).toBeVisible()
    expect(
      screen.getByText(
        text('gpuIdleUnavailable', { count: 10, unavailable: 8 })
      )
    ).toBeVisible()
  })

  it('counts GPUs a ready node no longer offers as unavailable', () => {
    renderNodes([node('a', { allocatable: 7 })])

    expect(
      screen.getByText(text('gpuIdleUnavailable', { count: 2, unavailable: 1 }))
    ).toBeVisible()
  })

  it('counts vGPUs apart from whole GPUs and draws many of them as a bar', () => {
    renderNodes([
      node('a'),
      node('v', { mode: 'vgpu', capacity: 40, allocatable: 40, allocated: 10 }),
    ])

    expect(screen.getByText(text('gpuAllocated'))).toBeVisible()
    expect(
      screen.getByText(text('vgpuAllocated', { allocated: 10, capacity: 40 }))
    ).toBeVisible()
    const [whole, vgpu] = screen.getAllByRole('img')
    expect(whole.children).toHaveLength(8)
    expect(vgpu.children).toHaveLength(3)
  })

  it('leads with vGPUs when no node is in whole mode', () => {
    renderNodes([node('v', { mode: 'vgpu' })])

    expect(screen.getByText(text('vgpuOnly'))).toBeVisible()
    expect(screen.queryByText(text('gpuAllocated'))).toBeNull()
  })

  it('says so when there are no GPU nodes or they cannot be read', () => {
    renderNodes([])
    renderNodes([], new Error('forbidden'))

    expect(screen.getByText(text('noGPUs'))).toBeVisible()
    expect(screen.getByText('forbidden')).toBeVisible()
  })
})
