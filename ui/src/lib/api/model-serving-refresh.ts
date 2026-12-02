import { useCallback } from 'react'
import { useQueryClient, type QueryKey } from '@tanstack/react-query'

// What a change on the model serving pages can make stale, by the first part
// of its query key. The queries of a cluster add the cluster's name after it.
// Queries nothing here changes, such as usage and service health, are not
// listed.
export const MODEL_SERVING_QUERIES = {
  storage: 'model-serving-storage',
  models: 'model-serving-models',
  serviceOptions: 'model-serving-service-options',
  status: 'model-serving-status',
  llmd: 'model-serving-llmd',
  fluid: 'model-serving-fluid',
  datasets: 'model-serving-datasets',
  services: 'model-serving-services',
  gpus: 'model-serving-gpus',
  gpuComponents: 'model-serving-gpu-components',
  gateway: 'model-gateway',
  // The callers' quotas are kept under the callers.
  callers: 'model-callers',
} as const

type ModelServingQuery = keyof typeof MODEL_SERVING_QUERIES

// What each change makes stale, read again in this order. A component says
// what it changed and when to read again: some changes may have happened even
// though the request failed.
const STALE_AFTER = {
  inferenceService: ['services'],
  // The gateway lists what it publishes.
  publication: ['services', 'gateway'],
  caller: ['callers'],
  gateway: ['gateway'],
  // An upgraded gateway can limit its callers.
  gatewayUpgrade: ['gateway', 'callers'],
  storage: ['storage'],
  model: ['models'],
  gpuNodeMode: ['gpus'],
  lws: ['status'],
  // The service form reads whether llm-d can be chosen from the status.
  llmd: ['llmd', 'status'],
  fluid: ['fluid'],
  // The GPUs page lists nodes by what the components make of them.
  gpuComponent: ['gpuComponents', 'gpus'],
} as const satisfies Record<string, readonly ModelServingQuery[]>

export type ModelServingChange = keyof typeof STALE_AFTER

// staleAfter lists the query keys a change makes stale. Each matches every
// query that starts with it, in every cluster.
export function staleAfter(change: ModelServingChange): QueryKey[] {
  return STALE_AFTER[change].map((query) => [MODEL_SERVING_QUERIES[query]])
}

// useRefreshAfter returns a function that reads again what a change made
// stale, and resolves once that is read.
export function useRefreshAfter() {
  const queryClient = useQueryClient()
  return useCallback(
    (change: ModelServingChange) =>
      Promise.all(
        staleAfter(change).map((queryKey) =>
          queryClient.invalidateQueries({ queryKey })
        )
      ),
    [queryClient]
  )
}
