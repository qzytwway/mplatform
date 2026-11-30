import { SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { CreateInferenceServiceRequest } from '@/lib/api/model-serving'

import {
  formatTolerations,
  formValuesFromRequest,
  parseLabels,
  parseTolerations,
  requestFromFormValues,
} from './service-form'

const single: CreateInferenceServiceRequest = {
  name: 'qwen',
  namespace: 'ai',
  modelId: 3,
  runtime: 'vllm',
  image: 'vllm/vllm-openai:latest',
  mode: 'single',
  replicas: 2,
  groupSize: 1,
  gpuCount: 4,
  cpu: '8',
  memory: '32Gi',
  nodeName: 'gpu-1',
  extraArgs: ['--max-model-len', '8192'],
  env: [{ name: 'HF_TOKEN', value: 'hf abc=1' }],
  nodeSelector: { gpu: 'h100' },
  tolerations: [
    { key: 'nvidia.com/gpu', operator: 'Exists', effect: 'NoSchedule' },
  ],
  priorityClassName: 'inference',
  vgpu: { memory: 0, memoryPercentage: 50, cores: 30 },
}

const pd: CreateInferenceServiceRequest = {
  name: 'qwen-pd',
  namespace: 'ai',
  modelId: 3,
  runtime: 'sglang',
  image: 'lmsysorg/sglang:latest',
  mode: 'pd',
  replicas: 0,
  groupSize: 1,
  gpuCount: 0,
  cpu: '',
  memory: '',
  nodeName: '',
  extraArgs: [],
  env: [],
  nodeSelector: {},
  tolerations: [],
  priorityClassName: '',
  pd: {
    prefill: {
      replicas: 2,
      groupSize: 2,
      gpuCount: 8,
      extraArgs: ['--chunked-prefill-size', '16384'],
      image: 'my/sglang:prefill',
      cpu: '16',
      memory: '',
      env: [{ name: 'SGLANG_LOG', value: 'debug' }],
      nodeSelector: { gpu: 'h800' },
      tolerations: [{ key: 'pool', operator: 'Equal', value: 'prefill' }],
    },
    decode: {
      replicas: 3,
      groupSize: 1,
      gpuCount: 4,
      extraArgs: [],
      image: '',
      cpu: '',
      memory: '128Gi',
      env: [],
      nodeSelector: {},
      tolerations: [],
    },
    routerImage: '',
    routerReplicas: 2,
    routerPolicy: 'round_robin',
    transferBackend: 'mooncake',
    ibDevices: 'mlx5_0',
  },
  rdma: {
    mode: 'device-plugin',
    resource: 'rdma/hca',
    resourceCount: 1,
    networks: 'default/rdma',
  },
}

// A vLLM PD service routed by llm-d, recorded as the backend records it:
// without the Engine router's settings, and with only the images given.
const llmdPD: CreateInferenceServiceRequest = {
  ...pd,
  runtime: 'vllm',
  image: 'vllm/vllm-openai:v0.33.0',
  pd: {
    ...pd.pd!,
    routerImage: '',
    routerReplicas: 0,
    routerPolicy: '',
    transferBackend: 'nixl',
    ibDevices: '',
  },
  rdma: undefined,
  routing: 'llm-d',
  llmd: { eppImage: 'registry.local/epp:1' },
}

describe('service form values', () => {
  it.each([
    ['single node with vGPUs', single],
    ['pd over rdma', pd],
    ['pd routed by llm-d', llmdPD],
  ])('round-trips a recorded %s request', (_, request) => {
    const engine = request.runtime === 'vllm' ? VLLM_ENGINE : SGLANG_ENGINE
    expect(
      requestFromFormValues(formValuesFromRequest(request, engine))
    ).toEqual(request)
  })

  it('reads the nulls the backend sends for empty fields', () => {
    const recorded = {
      ...single,
      vgpu: undefined,
      extraArgs: null,
      env: null,
      nodeSelector: null,
      tolerations: null,
    } as unknown as CreateInferenceServiceRequest

    const values = formValuesFromRequest(recorded, VLLM_ENGINE)

    expect(values.gpuType).toBe('whole')
    expect(values.extraArgs).toBe('')
    expect(values.env).toBe('')
    expect(values.scheduling).toEqual({
      nodeSelector: '',
      tolerations: '',
      priorityClassName: 'inference',
    })
  })
})

describe('llm-d routing', () => {
  it('leaves routing out of requests that keep the default', () => {
    const request = requestFromFormValues(
      formValuesFromRequest(pd, SGLANG_ENGINE)
    )

    expect(request).not.toHaveProperty('routing')
    expect(request).not.toHaveProperty('llmd')
    expect(request.pd).toMatchObject({
      routerReplicas: 2,
      routerPolicy: 'round_robin',
    })
  })

  it('replaces the Engine router of a PD service', () => {
    const values = {
      ...formValuesFromRequest(pd, SGLANG_ENGINE),
      routing: 'llm-d' as const,
      llmd: {
        eppImage: ' registry.local/epp:1 ',
        proxyImage: '',
        sidecarImage: 'registry.local/sidecar:1',
      },
    }

    const request = requestFromFormValues(values)

    expect(request.routing).toBe('llm-d')
    expect(request.llmd).toEqual({
      eppImage: 'registry.local/epp:1',
      sidecarImage: 'registry.local/sidecar:1',
    })
    // Hidden, they would only be checked and dropped.
    expect(request.pd).toMatchObject({
      routerImage: '',
      routerReplicas: 0,
      routerPolicy: '',
    })
  })

  it('runs the routing proxy only under PD disaggregation', () => {
    const values = {
      ...formValuesFromRequest(single, VLLM_ENGINE),
      routing: 'llm-d' as const,
      llmd: { eppImage: '', proxyImage: '', sidecarImage: 'registry.local/x' },
    }

    expect(requestFromFormValues(values).llmd).toEqual({})
  })
})

describe('tolerations', () => {
  it('reads the syntax of kubectl taint', () => {
    expect(
      parseTolerations(
        [
          'nvidia.com/gpu=present:NoSchedule',
          'nvidia.com/gpu:NoExecute',
          '  dedicated  ',
          'pool=decode',
          '*',
          '*:PreferNoSchedule',
          '',
        ].join('\n')
      )
    ).toEqual([
      {
        key: 'nvidia.com/gpu',
        operator: 'Equal',
        value: 'present',
        effect: 'NoSchedule',
      },
      { key: 'nvidia.com/gpu', operator: 'Exists', effect: 'NoExecute' },
      { key: 'dedicated', operator: 'Exists' },
      { key: 'pool', operator: 'Equal', value: 'decode' },
      { key: '', operator: 'Exists' },
      { key: '', operator: 'Exists', effect: 'PreferNoSchedule' },
    ])
  })

  it('writes what it reads', () => {
    const text = [
      'nvidia.com/gpu=present:NoSchedule',
      'nvidia.com/gpu:NoExecute',
      'dedicated',
      'pool=decode',
      '*',
    ].join('\n')

    expect(formatTolerations(parseTolerations(text))).toBe(text)
  })

  it('writes an empty operator as Equal, as Kubernetes reads it', () => {
    expect(formatTolerations([{ key: 'pool', value: 'a' }])).toBe('pool=a')
  })
})

describe('node labels', () => {
  it('reads one label per line', () => {
    expect(parseLabels('gpu = h100\n\nzone=a\nbare')).toEqual({
      gpu: 'h100',
      zone: 'a',
      bare: '',
    })
  })
})
