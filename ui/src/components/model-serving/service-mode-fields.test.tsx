/// <reference types="@testing-library/jest-dom" />
import { SERVICE_OPTIONS, SGLANG_ENGINE, VLLM_ENGINE } from '@/test/engines'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { InferenceRuntime } from '@/lib/api/model-serving'

import type { PDRoleValues, ServiceModeValues } from './service-form'
import { ServiceModeFields } from './service-mode-fields'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const SERVICE = { image: 'lmsysorg/sglang:v0.5', cpu: '8', memory: '' }
const SERVICE_IMAGE = SERVICE.image

const ROLE: PDRoleValues = {
  replicas: '1',
  groupSize: '1',
  gpuCount: '1',
  extraArgs: '',
  image: '',
  cpu: '',
  memory: '',
  env: '',
}

const VALUES: ServiceModeValues = {
  replicas: '1',
  groupSize: '2',
  prefill: ROLE,
  decode: ROLE,
}

// What the create dialog holds after switching to vLLM.

const IMAGES_DIFFER = 'modelServing.services.roleImagesDiffer'
const SINGLE_NODE_HINT = 'modelServing.services.nodesPerReplicaVLLMHint'
const VLLM_IMAGES_MUST_MATCH = 'modelServing.services.roleImagesMustMatchVLLM'

function renderPD(
  patch: Partial<ServiceModeValues>,
  {
    runtime = 'sglang',
    onValuesChange = () => {},
  }: {
    runtime?: InferenceRuntime
    onValuesChange?: (values: ServiceModeValues) => void
  } = {}
) {
  render(
    <ServiceModeFields
      mode="pd"
      onModeChange={() => {}}
      blockers={{ single: undefined, multi: undefined, pd: undefined }}
      values={{ ...VALUES, ...patch }}
      onValuesChange={onValuesChange}
      engine={runtime === 'vllm' ? VLLM_ENGINE : SGLANG_ENGINE}
      options={SERVICE_OPTIONS}
      gpuCountLabel="GPUs per pod"
      service={SERVICE}
    />
  )
}

describe('ServiceModeFields in PD mode', () => {
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
  })

  it('warns about nothing by default', () => {
    renderPD({})

    expect(screen.queryByText(IMAGES_DIFFER)).not.toBeInTheDocument()
  })

  it.each([
    ['prefill sets another image', { image: 'my/sglang:v0.6' }, true],
    ['prefill repeats the service image', { image: SERVICE_IMAGE }, false],
  ])('warns when role images differ: %s', (_, prefill, warns) => {
    renderPD({ prefill: { ...ROLE, ...prefill } })

    expect(!!screen.queryByText(IMAGES_DIFFER)).toBe(warns)
  })

  it.each([
    ['prefill sets another image', { image: 'my/vllm:nixl' }, {}, true],
    [
      'both roles set the same other image',
      { image: 'my/vllm:nixl' },
      { image: 'my/vllm:nixl' },
      false,
    ],
    ['decode repeats the service image', {}, { image: SERVICE_IMAGE }, false],
  ])(
    'says vLLM rejects differing role images: %s',
    (_, prefill, decode, rejects) => {
      renderPD(
        {
          prefill: { ...ROLE, ...prefill },
          decode: { ...ROLE, ...decode },
        },
        { runtime: 'vllm' }
      )

      expect(!!screen.queryByText(VLLM_IMAGES_MUST_MATCH)).toBe(rejects)
      expect(screen.queryByText(IMAGES_DIFFER)).not.toBeInTheDocument()
    }
  )

  it('changes the role whose field is edited', () => {
    const onValuesChange = vi.fn()
    renderPD({}, { onValuesChange })

    fireEvent.change(
      screen.getByLabelText('common.fields.replicas', {
        selector: '#inference-decode-replicas',
      }),
      { target: { value: '3' } }
    )

    expect(onValuesChange).toHaveBeenLastCalledWith({
      ...VALUES,
      decode: { ...ROLE, replicas: '3' },
    })
  })

  it('changes a role override in its advanced settings', () => {
    const onValuesChange = vi.fn()
    renderPD({}, { onValuesChange })

    fireEvent.click(screen.getAllByText('common.fields.advancedSettings')[0])
    const cpu = screen.getByLabelText('common.fields.cpu', {
      selector: '#inference-prefill-cpu',
    })
    fireEvent.change(cpu, { target: { value: '16' } })

    expect(cpu).toHaveAttribute('placeholder', SERVICE.cpu)
    expect(
      screen.getByLabelText('common.fields.memory', {
        selector: '#inference-prefill-memory',
      })
    ).toHaveAttribute('placeholder', 'modelServing.services.inheritService')
    expect(onValuesChange).toHaveBeenLastCalledWith({
      ...VALUES,
      prefill: { ...ROLE, cpu: '16' },
    })
  })

  it.each([
    ['sglang', false],
    ['vllm', true],
  ] as const)('locks nodes per replica of %s: %s', (runtime, locked) => {
    renderPD({}, { runtime })

    for (const role of ['prefill', 'decode']) {
      const input = screen.getByLabelText(
        'modelServing.services.nodesPerReplica',
        { selector: `#inference-${role}-group-size` }
      )
      if (locked) {
        expect(input).toBeDisabled()
        expect(input).toHaveAccessibleDescription(SINGLE_NODE_HINT)
      } else {
        expect(input).toBeEnabled()
        expect(input).not.toHaveAttribute('aria-describedby')
      }
    }
    expect(screen.queryAllByText(SINGLE_NODE_HINT)).toHaveLength(locked ? 2 : 0)
  })

  it.each([
    [
      'sglang',
      '--chunked-prefill-size 16384',
      'SGLANG_DISAGGREGATION_QUEUE_SIZE=4',
    ],
    ['vllm', '--max-num-batched-tokens 16384', 'UCX_NET_DEVICES=mlx5_0:1'],
  ] as const)(
    'suggests role settings of %s',
    (runtime, prefillArgs, decodeEnv) => {
      renderPD({}, { runtime })

      expect(
        document.getElementById('inference-prefill-extra-args')
      ).toHaveAttribute('placeholder', prefillArgs)
      fireEvent.click(screen.getAllByText('common.fields.advancedSettings')[1])
      expect(document.getElementById('inference-decode-env')).toHaveAttribute(
        'placeholder',
        decodeEnv
      )
    }
  )
})
