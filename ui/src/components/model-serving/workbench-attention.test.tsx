/// <reference types="@testing-library/jest-dom" />
import { fireEvent, render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import { WorkbenchAttention } from './workbench-attention'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      values ? `${key} ${JSON.stringify(values)}` : key,
  }),
}))
vi.mock('@/lib/api/alerts', async (original) => ({
  ...(await original<typeof import('@/lib/api/alerts')>()),
  useAlertRules: () => ({ data: [], isLoading: false, error: null }),
}))
vi.mock('@/lib/api/model-gateway', () => ({
  useCallerQuotas: () => ({ data: undefined }),
  useGatewayStatus: () => ({ data: undefined, isLoading: false }),
}))
vi.mock('@/lib/api/model-serving', () => ({
  useModelServingStatus: () => ({ data: undefined }),
}))

const text = (key: string) => `modelServing.workbench.attention.${key}`

const downNodes = (count: number): GPUNode[] =>
  Array.from({ length: count }, (_, index) => ({
    name: `node-${index}`,
    product: '',
    mode: 'whole',
    capacity: 8,
    allocatable: 8,
    allocated: 0,
    ready: false,
  }))

function renderAttention(
  props: Partial<Parameters<typeof WorkbenchAttention>[0]> = {}
) {
  return render(
    <MemoryRouter>
      <WorkbenchAttention
        services={[]}
        health={new Map()}
        gpuNodes={[]}
        callers={[]}
        nearLimitCallers={[]}
        loading={false}
        failedSources={[]}
        {...props}
      />
    </MemoryRouter>
  )
}

describe('WorkbenchAttention', () => {
  it('lists the critical items first and names the severity', () => {
    renderAttention({
      gpuNodes: downNodes(1),
      failedSources: [{ name: 'metrics', to: '/metrics' }],
    })

    const links = screen.getAllByRole('link')
    expect(links).toHaveLength(2)
    expect(links[0]).toContainElement(screen.getByLabelText(text('critical')))
    expect(links[1]).toContainElement(screen.getByLabelText(text('warning')))
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('shows six items until all are asked for', () => {
    renderAttention({ gpuNodes: downNodes(8) })

    expect(screen.getAllByRole('link')).toHaveLength(6)
    fireEvent.click(
      screen.getByRole('button', { name: `${text('showAll')} {"count":8}` })
    )
    expect(screen.getAllByRole('link')).toHaveLength(8)
    fireEvent.click(screen.getByRole('button', { name: text('showLess') }))
    expect(screen.getAllByRole('link')).toHaveLength(6)
  })

  it('says all is good only once everything has loaded', () => {
    const { unmount } = renderAttention({ loading: true })
    expect(screen.queryByText(text('allGood'))).toBeNull()
    unmount()

    renderAttention()
    expect(screen.getByText(text('allGood'))).toBeVisible()
  })
})
