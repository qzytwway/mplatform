import { SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { CreateInferenceServiceRequest } from '@/lib/api/model-serving'

import {
  copyFormValues,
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
    transferBackend: 'mooncake',
    ibDevices: 'mlx5_0',
  },
  rdma: {
    mode: 'device-plugin',
    resource: 'rdma/hca',
    resourceCount: 1,
    networks: 'default/rdma',
  },
  // llm-d routes every PD service; default images are not recorded.
  routing: 'llm-d',
  llmd: {},
}

// A vLLM PD service, recorded as the backend records it: with only the
// llm-d images given.
const llmdPD: CreateInferenceServiceRequest = {
  ...pd,
  runtime: 'vllm',
  image: 'vllm/vllm-openai:v0.33.0',
  pd: {
    ...pd.pd!,
    transferBackend: 'nixl',
    ibDevices: '',
  },
  rdma: undefined,
  routing: 'llm-d',
  llmd: { eppImage: 'registry.local/epp:1' },
}

// A recorded request as the form sends it back: without what the cluster's
// network decides.
function withoutNetwork(
  request: CreateInferenceServiceRequest
): CreateInferenceServiceRequest {
  const sent = { ...request }
  delete sent.rdma
  if (!sent.pd) return sent
  return { ...sent, pd: { prefill: sent.pd.prefill, decode: sent.pd.decode } }
}

describe('service form values', () => {
  it.each([
    ['single node with vGPUs', single],
    ['pd over rdma', pd],
    ['vLLM pd with an llm-d image of its own', llmdPD],
  ])('round-trips a recorded %s request', (_, request) => {
    const engine = request.runtime === 'vllm' ? VLLM_ENGINE : SGLANG_ENGINE
    expect(
      requestFromFormValues(formValuesFromRequest(request, engine))
    ).toEqual(withoutNetwork(request))
  })

  // The cluster's network decides them, so an edit sends none of them back.
  it('leaves the RDMA and KV transfer of a recorded request out', () => {
    const edited = requestFromFormValues(
      formValuesFromRequest(pd, SGLANG_ENGINE)
    )

    expect(edited).not.toHaveProperty('rdma')
    expect(edited.pd).not.toHaveProperty('transferBackend')
    expect(edited.pd).not.toHaveProperty('ibDevices')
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

describe('a copy of a service', () => {
  it.each([
    ['single node with vGPUs', single],
    ['pd over rdma', pd],
    ['vLLM pd with an llm-d image of its own', llmdPD],
  ])('keeps all of a %s request but its name', (_, request) => {
    const engine = request.runtime === 'vllm' ? VLLM_ENGINE : SGLANG_ENGINE

    const values = copyFormValues(request, engine, [{ id: 3 }])

    expect(values.name).toBe('')
    expect(requestFromFormValues(values)).toEqual({
      ...withoutNetwork(request),
      name: '',
    })
  })

  it('leaves out a model that is no longer registered', () => {
    expect(copyFormValues(single, VLLM_ENGINE, [{ id: 4 }]).modelId).toBe('')
  })
})

describe('llm-d routing', () => {
  it('leaves routing out of requests that keep the default', () => {
    const request = requestFromFormValues(
      formValuesFromRequest(single, VLLM_ENGINE)
    )

    expect(request).not.toHaveProperty('routing')
    expect(request).not.toHaveProperty('llmd')
  })

  it('routes a PD service by llm-d whatever was chosen for other modes', () => {
    const values = {
      ...formValuesFromRequest(pd, SGLANG_ENGINE),
      routing: 'default' as const,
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
