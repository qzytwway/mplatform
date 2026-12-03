/// <reference types="@testing-library/jest-dom" />
import { VLLM_ENGINE } from '@/test/engines'
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import type { GPUNode } from '@/lib/api/model-serving'

import { defaultFormValues } from './service-form'
import { ServiceGPUSummary } from './service-gpu-summary'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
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
      screen.getByText('modelServing.services.gpuSummary.partial')
    ).toBeInTheDocument()
  })

  it('says when the nodes could not be read', () => {
    render(<ServiceGPUSummary values={values} nodes={undefined} failed />)
    expect(
      screen.getByText('modelServing.services.gpuSummary.unknown')
    ).toBeInTheDocument()
  })

  it('says no node has room for a single pod', () => {
    render(
      <ServiceGPUSummary values={values} nodes={[node('a', 1), node('b', 1)]} />
    )
    expect(
      screen.getByText('modelServing.services.gpuSummary.noneFit')
    ).toBeInTheDocument()
  })

  it('says it fits when they do', () => {
    render(<ServiceGPUSummary values={values} nodes={[node('a', 4)]} />)
    expect(
      screen.getByText('modelServing.services.gpuSummary.fits')
    ).toBeInTheDocument()
  })
})
