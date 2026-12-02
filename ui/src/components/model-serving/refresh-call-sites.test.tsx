/// <reference types="@testing-library/jest-dom" />
import type { ReactElement } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { GatewayStatus } from '@/lib/api/model-gateway'
import type { InferenceService } from '@/lib/api/model-serving'

import { FluidCard } from './fluid-card'
import { GatewayCard } from './gateway-card'
import { GPUComponentCards } from './gpu-component-cards'
import { LLMDCard } from './llmd-card'
import { LWSCard } from './lws-card'
import { ServicePublishCard } from './service-publish-card'

// These tests click what changes model serving on its cards and read which
// queries the card then reads again. The keys are written out, so a card
// that names the wrong change fails here.

const gateway = vi.hoisted(() => ({
  status: {
    installed: true,
    upgradeRequired: true,
    gateway: { nodeHost: '10.0.0.1', nodePort: 30080, address: 'http://gw' },
    charts: [],
    plugins: [],
  } as GatewayStatus,
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
}))
vi.mock('@/components/image-source-note', () => ({
  ImageSourceNote: () => null,
}))
vi.mock('@/components/chart-requirement', () => ({
  ChartRequirement: () => null,
}))
vi.mock('@/lib/api/model-gateway', () => ({
  useGatewayStatus: () => ({ data: gateway.status }),
  installGateway: vi.fn().mockResolvedValue({}),
  syncGateway: vi.fn().mockResolvedValue({}),
  upgradeGateway: vi.fn().mockResolvedValue({}),
  uninstallGateway: vi.fn().mockResolvedValue({}),
}))
vi.mock('@/lib/api/model-serving', () => {
  const addon = { installed: false, chart: { name: 'chart', version: '1.0.0' } }
  const done = () => vi.fn().mockResolvedValue({})
  return {
    setInferenceServicePublished: done(),
    installLWS: done(),
    uninstallLWS: done(),
    installLLMD: done(),
    uninstallLLMD: done(),
    installFluid: done(),
    uninstallFluid: done(),
    installGPUOperator: done(),
    uninstallGPUOperator: done(),
    installHAMi: done(),
    uninstallHAMi: done(),
    useModelServingStatus: () => ({ data: { ...addon, lws: false } }),
    useLLMDStatus: () => ({
      data: { ...addon, gatewayAPI: false, inferencePool: false },
    }),
    useFluidStatus: () => ({ data: { ...addon, crd: false } }),
    useGPUComponents: () => ({ data: { gpuOperator: addon, hami: addon } }),
  }
})

function rendered(card: ReactElement) {
  const queryClient = new QueryClient()
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
  const { container } = render(
    <QueryClientProvider client={queryClient}>{card}</QueryClientProvider>
  )
  const readAgain = () =>
    invalidate.mock.calls.map(([filters]) => filters?.queryKey)
  return { container, readAgain }
}

const click = (name: string) =>
  fireEvent.click(screen.getAllByRole('button', { name })[0])

describe('what the model serving cards read again', () => {
  beforeEach(() => {
    gateway.status.installed = true
    gateway.status.upgradeRequired = true
  })

  it('a published Inference Service and the gateway that lists it', async () => {
    const service = { namespace: 'default', name: 'qwen', published: false }
    const { readAgain } = rendered(
      <ServicePublishCard service={service as InferenceService} />
    )

    click('modelServing.services.publish')

    await waitFor(() =>
      expect(readAgain()).toEqual([
        ['model-serving-services'],
        ['model-gateway'],
      ])
    )
  })

  it('the gateway and the callers it can now limit, after an upgrade', async () => {
    const { readAgain } = rendered(<GatewayCard status={gateway.status} />)

    click('modelServing.gateway.upgrade')

    await waitFor(() =>
      expect(readAgain()).toEqual([['model-gateway'], ['model-callers']])
    )
  })

  it('nothing after a resync, which changes nothing they show', async () => {
    const { syncGateway } = await import('@/lib/api/model-gateway')
    const { readAgain } = rendered(<GatewayCard status={gateway.status} />)

    click('modelServing.gateway.sync')

    await waitFor(() => expect(syncGateway).toHaveBeenCalledOnce())
    expect(readAgain()).toEqual([])
  })

  it('the gateway after it is installed', async () => {
    gateway.status.installed = false
    const { container, readAgain } = rendered(
      <GatewayCard status={{ ...gateway.status, gateway: null }} />
    )

    fireEvent.submit(container.querySelector('form')!)

    await waitFor(() => expect(readAgain()).toEqual([['model-gateway']]))
  })

  it.each([
    ['LeaderWorkerSet', <LWSCard />, [['model-serving-status']]],
    [
      'llm-d, whose status the service form reads too',
      <LLMDCard />,
      [['model-serving-llmd'], ['model-serving-status']],
    ],
    ['Fluid', <FluidCard />, [['model-serving-fluid']]],
    [
      'a GPU component, and the nodes it changes',
      <GPUComponentCards />,
      [['model-serving-gpu-components'], ['model-serving-gpus']],
    ],
  ])('after installing %s', async (_, card, keys) => {
    const { readAgain } = rendered(card)

    click('modelServing.addons.install')

    await waitFor(() => expect(readAgain()).toEqual(keys))
  })
})
