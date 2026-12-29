import { SERVICE_OPTIONS, SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { ModelServingStatus } from '@/lib/api/model-serving'

import {
  ANY_NODE,
  defaultFormValues,
  type ServiceFormValues,
} from './service-form'
import {
  automaticChanges,
  changeEngine,
  changeGPUType,
  changeMode,
  changeModel,
  incompleteReason,
  pdRolesNeedOneImage,
} from './service-form-changes'

const STATUS: ModelServingStatus = {
  lws: true,
  disaggregatedSet: true,
  installed: true,
  chart: { name: 'lws' },
  inferencePool: true,
  rdmaResource: '',
}

const vllm = (patch: Partial<ServiceFormValues> = {}): ServiceFormValues => ({
  ...defaultFormValues(VLLM_ENGINE),
  ...patch,
})
const sglang = (patch: Partial<ServiceFormValues> = {}): ServiceFormValues => ({
  ...defaultFormValues(SGLANG_ENGINE),
  ...patch,
})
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
  it('moves to the image and parsers of the Engine', () => {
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
  })

  it('moves to the image of the Engine for the Deployment Mode', () => {
    const values = sglang({ mode: 'pd' })

    expect(changeEngine(values, SGLANG_ENGINE, VLLM_ENGINE).image).toBe(
      'vllm/vllm-openai:v0.33.0'
    )
  })

  it('keeps an image that was edited', () => {
    const values = vllm({ image: 'my/engine:dev' })

    expect(changeEngine(values, VLLM_ENGINE, SGLANG_ENGINE).image).toBe(
      'my/engine:dev'
    )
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

describe('automaticChanges', () => {
  it('is empty when a choice drops nothing the user set', () => {
    const values = vllm({ image: 'my/vllm:dev' })

    expect(
      automaticChanges(
        values,
        changeEngine(values, VLLM_ENGINE, SGLANG_ENGINE),
        'engine'
      )
    ).toEqual([])
    expect(
      automaticChanges(values, changeGPUType(values, 'vgpu'), 'gpuType')
    ).toEqual([])
    // The mode is the choice itself.
    expect(
      automaticChanges(values, changeMode(values, VLLM_ENGINE, 'pd'), 'mode')
    ).toEqual([])
  })

  it('names the mode, routing and parsers a Model cannot use', () => {
    const values = vllm({
      mode: 'multi',
      routing: 'llm-d',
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

    expect(automaticChanges(values, next, 'model')).toEqual([
      'mode',
      'routing',
      'parsers',
    ])
  })

  it('names the parsers and PD nodes another Engine drops', () => {
    const base = sglang({ toolCallParser: 'qwen25' })
    const values = {
      ...base,
      modeValues: {
        ...base.modeValues,
        decode: { ...base.modeValues.decode, groupSize: '3' },
      },
    }

    expect(
      automaticChanges(
        values,
        changeEngine(values, SGLANG_ENGINE, VLLM_ENGINE),
        'engine'
      )
    ).toEqual(['parsers', 'pdNodes'])
  })

  it('names the node and GPU count another GPU type drops', () => {
    const values = vllm({ nodeName: 'gpu-1', gpuCount: '0' })

    expect(
      automaticChanges(values, changeGPUType(values, 'vgpu'), 'gpuType')
    ).toEqual(['node', 'gpuCount'])
    expect(
      automaticChanges(
        vllm({ nodeName: ANY_NODE }),
        changeGPUType(vllm(), 'vgpu'),
        'gpuType'
      )
    ).toEqual([])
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
    expect(incompleteReason(complete(), VLLM_ENGINE)).toBeUndefined()
    expect(incompleteReason(complete({ modelId: '' }), VLLM_ENGINE)).toBe(
      'modelServing.services.incomplete.model'
    )
    expect(incompleteReason(complete({ namespace: '' }), VLLM_ENGINE)).toBe(
      'modelServing.services.incomplete.namespace'
    )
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
    expect(incompleteReason(pd, VLLM_ENGINE)).toBe(
      'modelServing.services.incomplete.roleImages'
    )
    expect(pdRolesNeedOneImage(pd, SGLANG_ENGINE)).toBe(false)
    expect(pdRolesNeedOneImage(withPrefillImage(complete()), VLLM_ENGINE)).toBe(
      false
    )
  })
})
