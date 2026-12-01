import { SERVICE_OPTIONS } from '@/test/engines'
import { describe, expect, it } from 'vitest'

import type { ModelServingStatus } from '@/lib/api/model-serving'

import { modeBlocker, routingBlocker } from './service-modes'

const status = (
  disaggregatedSet: boolean,
  inferencePool = false
): ModelServingStatus => ({
  lws: true,
  disaggregatedSet,
  installed: true,
  chart: { name: 'lws' },
  inferencePool,
})

describe('routingBlocker', () => {
  it.each([
    ['chat with the InferencePool CRD', 'chat', true, undefined],
    ['before a model is chosen', undefined, true, undefined],
    [
      'without the InferencePool CRD',
      'chat',
      false,
      'modelServing.services.routingBlockers.noInferencePool',
    ],
    [
      'embeddings',
      'embedding',
      true,
      'modelServing.services.modeBlockers.chatOnly',
    ],
  ] as const)('%s', (_, modelType, installed, want) => {
    expect(
      routingBlocker(modelType, status(true, installed), SERVICE_OPTIONS)
    ).toBe(want)
  })

  it('blocks llm-d while the status loads', () => {
    expect(routingBlocker('chat', undefined, SERVICE_OPTIONS)).toBe(
      'modelServing.services.routingBlockers.noInferencePool'
    )
  })
})

describe('modeBlocker', () => {
  it.each([
    ['single for embeddings', 'single', 'embedding', false, undefined],
    ['multi for chat', 'multi', 'chat', false, undefined],
    [
      'multi for embeddings',
      'multi',
      'embedding',
      true,
      'modelServing.services.modeBlockers.chatOnly',
    ],
    // Either runtime serves PD once DisaggregatedSet and llm-d are installed.
    ['pd for chat', 'pd', 'chat', true, undefined],
    ['pd before a model is chosen', 'pd', undefined, true, undefined],
    [
      'pd without DisaggregatedSet',
      'pd',
      'chat',
      false,
      'modelServing.services.modeBlockers.pdNotInstalled',
    ],
    [
      'pd for embeddings',
      'pd',
      'embedding',
      true,
      'modelServing.services.modeBlockers.chatOnly',
    ],
  ] as const)('%s', (_, mode, modelType, installed, want) => {
    expect(
      modeBlocker(mode, modelType, status(installed, true), SERVICE_OPTIONS)
    ).toBe(want)
  })

  it('blocks pd without llm-d, which routes every PD service', () => {
    expect(
      modeBlocker('pd', 'chat', status(true, false), SERVICE_OPTIONS)
    ).toBe('modelServing.services.modeBlockers.pdNeedsLLMD')
  })

  it('blocks pd while the status loads', () => {
    expect(modeBlocker('pd', 'chat', undefined, SERVICE_OPTIONS)).toBe(
      'modelServing.services.modeBlockers.pdNotInstalled'
    )
  })
})

describe('the rules the service options carry', () => {
  const ready = status(true, true)

  it('opens a mode to every Model when its rule says so', () => {
    const open = {
      ...SERVICE_OPTIONS,
      modes: {
        ...SERVICE_OPTIONS.modes,
        multi: { ...SERVICE_OPTIONS.modes.multi, chatOnly: false },
      },
    }

    expect(modeBlocker('multi', 'embedding', ready, open)).toBeUndefined()
    expect(modeBlocker('pd', 'embedding', ready, open)).toBe(
      'modelServing.services.modeBlockers.chatOnly'
    )
  })

  it('opens llm-d routing to every Model when its rule says so', () => {
    expect(
      routingBlocker('embedding', ready, {
        ...SERVICE_OPTIONS,
        llmdChatOnly: false,
      })
    ).toBeUndefined()
  })
})
