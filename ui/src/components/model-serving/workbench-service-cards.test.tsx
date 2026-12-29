/// <reference types="@testing-library/jest-dom" />
import { fireEvent, render, screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import type { InferenceService } from '@/lib/api/model-serving'

import type { ServiceHealth, ServiceThroughput } from './service-health'
import { WorkbenchServiceCards } from './workbench-service-cards'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, unknown>) =>
      values && !('defaultValue' in values)
        ? `${key} ${JSON.stringify(values)}`
        : key,
  }),
}))
vi.mock('@/lib/api/model-serving', () => ({
  useServiceOptions: () => ({
    data: { engines: [{ name: 'vllm', label: 'vLLM' }] },
  }),
}))

const text = (key: string, values?: object) =>
  `modelServing.workbench.${key}${values ? ` ${JSON.stringify(values)}` : ''}`

const service = (
  name: string,
  patch: Partial<InferenceService> = {}
): InferenceService => ({
  name,
  namespace: 'ai',
  model: `${name}-model`,
  modelType: 'chat',
  runtime: 'vllm',
  sourceType: 'local',
  mode: 'single',
  image: 'image',
  gpuCount: 4,
  groupSize: 1,
  roles: [{ name: 'default', replicas: 1, readyReplicas: 1, ready: true }],
  ready: true,
  stopped: false,
  published: true,
  endpoint: '',
  createdAt: '',
  ...patch,
})

const down = (name: string) =>
  service(name, {
    ready: false,
    roles: [{ name: 'default', replicas: 2, readyReplicas: 0, ready: false }],
  })

function renderCards(
  services: InferenceService[],
  health: Record<string, ServiceHealth> = {},
  throughput: ServiceThroughput | undefined = new Map()
) {
  render(
    <MemoryRouter>
      <WorkbenchServiceCards
        services={services}
        health={new Map(Object.entries(health))}
        throughput={throughput}
        start={0}
        end={100}
        step={10}
      />
    </MemoryRouter>
  )
}

const names = () => screen.getAllByRole('link').map((link) => link.textContent)

describe('WorkbenchServiceCards', () => {
  it('lists services with problems first and keeps the order otherwise', () => {
    renderCards(
      [
        service('b'),
        service('a'),
        service('off', { ready: false, stopped: true }),
        service('slow'),
        down('down'),
      ],
      { 'ai/slow': { kvCacheRatio: 0.93 } }
    )

    expect(names()).toEqual(['down', 'slow', 'b', 'a', 'off'])
  })

  it('shows the metrics, the trend and the deployment of a service', () => {
    renderCards(
      [service('chat')],
      {
        'ai/chat': {
          tokensPerSecond: 6200,
          firstTokenSeconds: 1.42,
          running: 48,
          queued: 12,
          kvCacheRatio: 0.93,
        },
      },
      new Map([
        [
          'ai/chat',
          [
            [0, 10],
            [10, 7000],
          ],
        ],
      ])
    )

    const card = within(screen.getByRole('listitem'))
    expect(card.getByRole('link')).toHaveAttribute(
      'href',
      expect.stringContaining('/ai/chat')
    )
    for (const value of [
      'vLLM',
      'chat-model',
      '6,200',
      '1,420 ms',
      '1/1',
      '4',
      'common.values.yes',
    ])
      expect(card.getByText(value)).toBeVisible()
    expect(card.getByText('93%')).toHaveClass('text-warning')
    expect(card.getByText('12')).toHaveClass('text-warning')
    expect(
      card.getByRole('img', {
        name: text('throughputTrend', { name: 'chat', max: '7,000' }),
      })
    ).toBeVisible()
  })

  it('keeps status and replicas without metrics', () => {
    renderCards([down('down'), service('quiet')])

    const [first, second] = screen.getAllByRole('listitem')
    expect(
      within(first).getByText(text('replicasReady', { ready: 0, replicas: 2 }))
    ).toBeVisible()
    expect(within(first).getByText(text('status.notReady'))).toBeVisible()
    expect(within(second).getByText(text('noTrend'))).toBeVisible()
    expect(within(second).getByText(text('status.ok'))).toBeVisible()
  })

  it('does not call the trend missing while it loads', () => {
    render(
      <MemoryRouter>
        <WorkbenchServiceCards
          services={[service('chat')]}
          health={new Map()}
          throughput={undefined}
          start={0}
          end={100}
          step={10}
        />
      </MemoryRouter>
    )

    expect(screen.queryByText(text('noTrend'))).toBeNull()
  })

  it('shows ten services until asked for all', () => {
    renderCards(Array.from({ length: 12 }, (_, index) => service(`s${index}`)))
    expect(names()).toHaveLength(10)

    fireEvent.click(
      screen.getByRole('button', {
        name: text('showAllServices', { count: 12 }),
      })
    )
    expect(names()).toHaveLength(12)

    fireEvent.click(
      screen.getByRole('button', { name: text('attention.showLess') })
    )
    expect(names()).toHaveLength(10)
  })
})
