import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import {
  staleAfter,
  useRefreshAfter,
  type ModelServingChange,
} from './model-serving-refresh'

// The keys are written out, not taken from the module's names, so a renamed
// key fails here.
const stale: Record<ModelServingChange, string[]> = {
  inferenceService: ['model-serving-services'],
  publication: ['model-serving-services', 'model-gateway'],
  caller: ['model-callers'],
  gateway: ['model-gateway'],
  gatewayUpgrade: ['model-gateway', 'model-callers'],
  storage: ['model-serving-storage'],
  model: ['model-serving-models'],
  gpuNodeMode: ['model-serving-gpus'],
  lws: ['model-serving-status'],
  llmd: ['model-serving-llmd', 'model-serving-status'],
  fluid: ['model-serving-fluid'],
  gpuComponent: ['model-serving-gpu-components', 'model-serving-gpus'],
}

// Everything the model serving pages keep, as their queries key it.
const cached = [
  ['model-serving-storage'],
  ['model-serving-models'],
  ['model-serving-service-options'],
  ['model-serving-status', 'dev'],
  ['model-serving-llmd', 'dev'],
  ['model-serving-fluid', 'dev'],
  ['model-serving-datasets', 'dev'],
  ['model-serving-services', 'dev'],
  ['model-serving-services', 'dev', 'default', 'qwen'],
  ['model-serving-services', 'prod'],
  ['model-serving-gpus', 'dev'],
  ['model-serving-gpu-components', 'dev'],
  ['model-gateway', 'dev'],
  ['model-callers', 'dev'],
  ['model-callers', 'dev', 'quotas'],
]

// refreshed lists what a change made stale, in the order of cached.
function refreshed(change: ModelServingChange) {
  const queryClient = new QueryClient()
  for (const key of cached) queryClient.setQueryData(key, {})
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  const { result } = renderHook(() => useRefreshAfter(), { wrapper })
  void result.current(change)
  return cached
    .filter((key) => queryClient.getQueryState(key)?.isInvalidated)
    .map((key) => key.join('/'))
}

describe('what a change to model serving makes stale', () => {
  it.each(Object.entries(stale))('%s', (change, keys) => {
    expect(staleAfter(change as ModelServingChange)).toEqual(
      keys.map((key) => [key])
    )
  })

  it('reads the Inference Services and the gateway again after a publish, in every cluster', () => {
    expect(refreshed('publication')).toEqual([
      'model-serving-services/dev',
      'model-serving-services/dev/default/qwen',
      'model-serving-services/prod',
      'model-gateway/dev',
    ])
  })

  it('reads the quotas again with the callers they belong to', () => {
    expect(refreshed('caller')).toEqual([
      'model-callers/dev',
      'model-callers/dev/quotas',
    ])
  })

  it('reads the callers again after a gateway upgrade, which gives them limits', () => {
    expect(refreshed('gatewayUpgrade')).toEqual([
      'model-gateway/dev',
      'model-callers/dev',
      'model-callers/dev/quotas',
    ])
  })

  it('leaves the services alone when an Add-on changes', () => {
    expect(refreshed('llmd')).toEqual([
      'model-serving-status/dev',
      'model-serving-llmd/dev',
    ])
  })
})
