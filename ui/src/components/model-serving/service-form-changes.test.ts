import { SERVICE_OPTIONS, SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { ModelServingStatus } from '@/lib/api/model-serving'

import { defaultFormValues, type ServiceFormValues } from './service-form'
import {
  changeEngine,
  changeGPUType,
  changeMode,
  changeModel,
  changeNetwork,
  isIncomplete,
  pdRolesNeedOneImage,
  rdmaModeNotAllowed,
} from './service-form-changes'

const STATUS: ModelServingStatus = {
  lws: true,
  disaggregatedSet: true,
  installed: true,
  chart: { name: 'lws' },
  inferencePool: true,
}

const vllm = (patch: Partial<ServiceFormValues> = {}): ServiceFormValues => ({
  ...defaultFormValues(VLLM_ENGINE),
  ...patch,
})
const sglang = (patch: Partial<ServiceFormValues> = {}): ServiceFormValues => ({
  ...defaultFormValues(SGLANG_ENGINE),
  ...patch,
})
const withRDMA = (
  values: ServiceFormValues,
  rdma: ServiceFormValues['networkValues']['rdma']
) => ({ ...values.networkValues, rdma })

describe('changeMode', () => {
  it('moves the default image to the one of the mode', () => {
    const pd = changeMode(vllm(), VLLM_ENGINE, 'pd')

    expect(pd.mode).toBe('pd')
    expect(pd.image).toBe('vllm/vllm-openai:v0.33.0')
    expect(changeMode(pd, VLLM_ENGINE, 'multi').image).toBe(
      'vllm/vllm-openai:latest'
    )
  })

  it('keeps an image that was edited', () => {
    const values = vllm({ image: 'my/vllm:dev' })

    expect(changeMode(values, VLLM_ENGINE, 'pd').image).toBe('my/vllm:dev')
  })
})

describe('changeEngine', () => {
  it('moves to the image, parsers and transfer backend of the Engine', () => {
    const values = vllm({
      mode: 'pd',
      image: 'vllm/vllm-openai:v0.33.0',
      toolCallParser: 'hermes',
      reasoningParser: 'qwen3',
    })

    const next = changeEngine(values, VLLM_ENGINE, SGLANG_ENGINE)

    expect(next.runtime).toBe('sglang')
    expect(next.image).toBe('lmsysorg/sglang:latest')
    expect(next.toolCallParser).toBe('')
    expect(next.reasoningParser).toBe('')
    expect(next.modeValues.transferBackend).toBe('mooncake-tcp')
  })

  it('moves to the image of the Engine for the Deployment Mode', () => {
    const values = sglang({ mode: 'pd' })

    expect(changeEngine(values, SGLANG_ENGINE, VLLM_ENGINE).image).toBe(
      'vllm/vllm-openai:v0.33.0'
    )
  })

  it('replaces a transfer backend the other Engine may not have', () => {
    const base = sglang()
    const values: ServiceFormValues = {
      ...base,
      modeValues: { ...base.modeValues, transferBackend: 'mooncake' },
    }

    expect(
      changeEngine(values, SGLANG_ENGINE, VLLM_ENGINE).modeValues
        .transferBackend
    ).toBe('nixl')
  })

  it('keeps an image that was edited', () => {
    const values = vllm({ image: 'my/engine:dev' })

    expect(changeEngine(values, VLLM_ENGINE, SGLANG_ENGINE).image).toBe(
      'my/engine:dev'
    )
  })

  it('picks the transfer backend for RDMA when it is on', () => {
    const values = vllm()
    const onRDMA = { ...values, networkValues: withRDMA(values, 'host') }

    expect(
      changeEngine(onRDMA, VLLM_ENGINE, SGLANG_ENGINE).modeValues
        .transferBackend
    ).toBe('mooncake')
  })

  it('drops PD groups of several nodes for an Engine that runs one', () => {
    const base = sglang()
    const values = {
      ...base,
      modeValues: {
        ...base.modeValues,
        prefill: { ...base.modeValues.prefill, groupSize: '2' },
        decode: { ...base.modeValues.decode, groupSize: '3' },
      },
    }

    const next = changeEngine(values, SGLANG_ENGINE, VLLM_ENGINE)

    expect(next.modeValues.prefill.groupSize).toBe('1')
    expect(next.modeValues.decode.groupSize).toBe('1')
    expect(
      changeEngine(values, SGLANG_ENGINE, SGLANG_ENGINE).modeValues.prefill
        .groupSize
    ).toBe('2')
  })
})

describe('changeNetwork', () => {
  it('follows RDMA with the transfer backend', () => {
    const values = sglang()

    const on = changeNetwork(
      values,
      SGLANG_ENGINE,
      withRDMA(values, 'device-plugin')
    )
    const off = changeNetwork(on, SGLANG_ENGINE, withRDMA(on, 'none'))

    expect(on.networkValues.rdma).toBe('device-plugin')
    expect(on.modeValues.transferBackend).toBe('mooncake')
    expect(off.modeValues.transferBackend).toBe('mooncake-tcp')
  })

  it('keeps a transfer backend other than the default', () => {
    const base = sglang()
    const values: ServiceFormValues = {
      ...base,
      modeValues: { ...base.modeValues, transferBackend: 'nixl' },
    }

    const next = changeNetwork(values, SGLANG_ENGINE, withRDMA(values, 'host'))

    expect(next.modeValues.transferBackend).toBe('nixl')
  })

  it('keeps the RDMA transfer backend while RDMA stays on', () => {
    const base = sglang()
    const values: ServiceFormValues = {
      ...base,
      networkValues: withRDMA(base, 'device-plugin'),
      modeValues: { ...base.modeValues, transferBackend: 'mooncake' },
    }

    const next = changeNetwork(values, SGLANG_ENGINE, {
      ...values.networkValues,
      rdma: 'host',
      resource: 'rdma/hca',
    })

    expect(next.networkValues.resource).toBe('rdma/hca')
    expect(next.modeValues.transferBackend).toBe('mooncake')
  })
})

describe('changeModel', () => {
  it('keeps the mode and routing a chat Model can run', () => {
    const values = sglang({
      mode: 'pd',
      routing: 'llm-d',
      toolCallParser: 'qwen25',
    })

    const next = changeModel(
      values,
      SGLANG_ENGINE,
      '7',
      'chat',
      STATUS,
      SERVICE_OPTIONS
    )

    expect(next.modelId).toBe('7')
    expect(next.mode).toBe('pd')
    expect(next.routing).toBe('llm-d')
    expect(next.toolCallParser).toBe('qwen25')
  })

  it('falls back to what an embedding Model can run', () => {
    const values = vllm({
      mode: 'pd',
      image: 'vllm/vllm-openai:v0.33.0',
      routing: 'llm-d',
      toolCallParser: 'hermes',
      reasoningParser: 'qwen3',
    })

    const next = changeModel(
      values,
      VLLM_ENGINE,
      '7',
      'embedding',
      STATUS,
      SERVICE_OPTIONS
    )

    expect(next.mode).toBe('single')
    expect(next.image).toBe('vllm/vllm-openai:latest')
    expect(next.routing).toBe('default')
    expect(next.toolCallParser).toBe('')
    expect(next.reasoningParser).toBe('')
  })

  it('falls back from multi-node keeping an image that was edited', () => {
    const values = vllm({ mode: 'multi', image: 'my/vllm:dev' })

    const next = changeModel(
      values,
      VLLM_ENGINE,
      '7',
      'embedding',
      STATUS,
      SERVICE_OPTIONS
    )

    expect(next.mode).toBe('single')
    expect(next.image).toBe('my/vllm:dev')
  })

  it('falls back from PD in a cluster that cannot run it', () => {
    const values = sglang({ mode: 'pd' })

    const next = changeModel(
      values,
      SGLANG_ENGINE,
      '7',
      'chat',
      {
        ...STATUS,
        disaggregatedSet: false,
      },
      SERVICE_OPTIONS
    )

    expect(next.mode).toBe('single')
  })

  it('falls back from llm-d routing without its InferencePool', () => {
    const values = sglang({ routing: 'llm-d' })

    const next = changeModel(
      values,
      SGLANG_ENGINE,
      '7',
      'chat',
      {
        ...STATUS,
        inferencePool: false,
      },
      SERVICE_OPTIONS
    )

    expect(next.routing).toBe('default')
  })
})

describe('changeGPUType', () => {
  it('forgets the node, which serves the other type', () => {
    const next = changeGPUType(vllm({ nodeName: 'gpu-1' }), 'vgpu')

    expect(next.gpuType).toBe('vgpu')
    expect(next.nodeName).toBe('__any__')
  })

  it('asks for at least one vGPU', () => {
    expect(changeGPUType(vllm({ gpuCount: '0' }), 'vgpu').gpuCount).toBe('1')
    expect(changeGPUType(vllm({ gpuCount: '' }), 'vgpu').gpuCount).toBe('1')
    expect(changeGPUType(vllm({ gpuCount: '0' }), 'whole').gpuCount).toBe('0')
    expect(changeGPUType(vllm({ gpuCount: '4' }), 'vgpu').gpuCount).toBe('4')
  })
})

describe('what keeps the form from being submitted', () => {
  const complete = (patch: Partial<ServiceFormValues> = {}) =>
    vllm({ modelId: '1', namespace: 'default', ...patch })
  const withPrefillImage = (values: ServiceFormValues): ServiceFormValues => ({
    ...values,
    modeValues: {
      ...values.modeValues,
      prefill: { ...values.modeValues.prefill, image: 'my/prefill:dev' },
    },
  })

  it('is nothing once a Model and a namespace are chosen', () => {
    expect(isIncomplete(complete(), VLLM_ENGINE, SERVICE_OPTIONS)).toBe(false)
    expect(
      isIncomplete(complete({ modelId: '' }), VLLM_ENGINE, SERVICE_OPTIONS)
    ).toBe(true)
    expect(
      isIncomplete(complete({ namespace: '' }), VLLM_ENGINE, SERVICE_OPTIONS)
    ).toBe(true)
  })

  it('is PD roles on different images with an Engine that needs one', () => {
    const pd = withPrefillImage(complete({ mode: 'pd' }))

    const decodeOnly: ServiceFormValues = {
      ...complete({ mode: 'pd' }),
      modeValues: {
        ...pd.modeValues,
        prefill: complete().modeValues.prefill,
        decode: { ...pd.modeValues.decode, image: 'my/decode:dev' },
      },
    }

    expect(pdRolesNeedOneImage(pd, VLLM_ENGINE)).toBe(true)
    expect(pdRolesNeedOneImage(decodeOnly, VLLM_ENGINE)).toBe(true)
    expect(isIncomplete(pd, VLLM_ENGINE, SERVICE_OPTIONS)).toBe(true)
    expect(pdRolesNeedOneImage(pd, SGLANG_ENGINE)).toBe(false)
    expect(pdRolesNeedOneImage(withPrefillImage(complete()), VLLM_ENGINE)).toBe(
      false
    )
  })

  it('is a PD service on the host network, as llm-d routes it', () => {
    const base = complete({ mode: 'pd' })
    const onHost = { ...base, networkValues: withRDMA(base, 'host') }

    expect(rdmaModeNotAllowed(onHost, SERVICE_OPTIONS)).toBe(true)
    expect(isIncomplete(onHost, SGLANG_ENGINE, SERVICE_OPTIONS)).toBe(true)
    expect(rdmaModeNotAllowed(base, SERVICE_OPTIONS)).toBe(false)
    expect(
      rdmaModeNotAllowed({ ...onHost, mode: 'multi' }, SERVICE_OPTIONS)
    ).toBe(false)
  })

  it('follows the RDMA modes the service options allow a mode', () => {
    const base = complete({ mode: 'pd' })
    const onHost = { ...base, networkValues: withRDMA(base, 'host') }
    const hostAllowed = {
      ...SERVICE_OPTIONS,
      modes: {
        ...SERVICE_OPTIONS.modes,
        pd: {
          ...SERVICE_OPTIONS.modes.pd,
          rdmaModes: ['device-plugin', 'host'],
        },
      },
    }

    expect(rdmaModeNotAllowed(onHost, hostAllowed)).toBe(false)
    expect(isIncomplete(onHost, SGLANG_ENGINE, hostAllowed)).toBe(false)
  })
})
