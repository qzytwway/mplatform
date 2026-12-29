/// <reference types="@testing-library/jest-dom" />
import { VLLM_ENGINE } from '@/test/engines'
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import { defaultFormValues } from './service-form'
import { ServiceGPUSummary } from './service-gpu-summary'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: object) =>
      options ? `${key} ${JSON.stringify(options)}` : key,
  }),
}))

const node = (name: string, free: number): GPUNode => ({
  name,
  product: '',
  mode: 'whole',
  capacity: 8,
  allocatable: 8,
  allocated: 8 - free,
  ready: true,
})

const note = (key: string, options?: object) =>
  screen.getByText(
    `modelServing.services.gpuSummary.${key}` +
      (options ? ` ${JSON.stringify(options)}` : '')
  )

const values = { ...defaultFormValues(VLLM_ENGINE), gpuCount: '2' }

describe('ServiceGPUSummary', () => {
  it('shows the total and a dash while the nodes load', () => {
    render(<ServiceGPUSummary values={values} nodes={undefined} />)
    expect(screen.getByText('2')).toBeInTheDocument()
    expect(screen.getByText('—')).toBeInTheDocument()
  })

  it('warns when the pods do not fit the free GPUs', () => {
    const three = {
      ...values,
      modeValues: { ...values.modeValues, replicas: '3' },
    }
    render(<ServiceGPUSummary values={three} nodes={[node('a', 4)]} />)
    expect(
      note('partial', {
        unit: 'GPU',
        mostFree: 4,
        mostLeft: 0,
        need: 2,
        placeable: 2,
        pods: 3,
      })
    ).toBeInTheDocument()
  })

  it('says when the nodes could not be read', () => {
    render(<ServiceGPUSummary values={values} nodes={undefined} failed />)
    expect(note('unknown')).toBeInTheDocument()
  })

  it('says how far a pod is from fitting any node', () => {
    render(
      <ServiceGPUSummary values={values} nodes={[node('a', 1), node('b', 1)]} />
    )
    expect(
      note('noneFit', {
        unit: 'GPU',
        mostFree: 1,
        mostLeft: 1,
        need: 2,
        placeable: 0,
        pods: 1,
      })
    ).toBeInTheDocument()
  })

  it('says when no GPU is free', () => {
    render(<ServiceGPUSummary values={values} nodes={[node('a', 0)]} />)
    expect(note('noneFree', { unit: 'GPU' })).toBeInTheDocument()
  })

  it('says it fits when they do', () => {
    render(<ServiceGPUSummary values={values} nodes={[node('a', 4)]} />)
    expect(note('fits', { unit: 'GPU' })).toBeInTheDocument()
  })

  it('does not promise room when node labels limit the pods', () => {
    const { container } = render(
      <ServiceGPUSummary
        values={{
          ...values,
          scheduling: { ...values.scheduling, nodeSelector: 'pool=none' },
        }}
        nodes={[node('a', 4)]}
      />
    )
    expect(note('fitsUnchecked', { unit: 'GPU' })).toBeInTheDocument()
    expect(container.querySelector('.text-success')).toBeNull()
  })

  it('says when the edited service could not be read', () => {
    render(
      <ServiceGPUSummary values={values} nodes={undefined} serviceFailed />
    )
    expect(note('unknownService')).toBeInTheDocument()
  })

  it('does not suggest fewer replicas when editing', () => {
    const three = {
      ...values,
      modeValues: { ...values.modeValues, replicas: '3' },
    }
    render(<ServiceGPUSummary values={three} nodes={[node('a', 4)]} editing />)
    expect(
      screen.getByText((text) => text.includes('gpuSummary.partialEditing'))
    ).toBeInTheDocument()
  })

  it('speaks of vGPUs when the service takes them', () => {
    render(
      <ServiceGPUSummary
        values={{ ...values, gpuType: 'vgpu' }}
        nodes={[{ ...node('a', 4), mode: 'vgpu' }]}
      />
    )
    expect(note('fits', { unit: 'vGPU' })).toBeInTheDocument()
  })

  it('warns about a service without GPUs, whatever the nodes', () => {
    const none = { ...values, gpuCount: '0' }
    const { rerender } = render(
      <ServiceGPUSummary values={none} nodes={[node('a', 4)]} />
    )
    expect(note('noGPU')).toBeInTheDocument()
    rerender(<ServiceGPUSummary values={none} nodes={undefined} failed />)
    expect(note('noGPU')).toBeInTheDocument()
  })
})
