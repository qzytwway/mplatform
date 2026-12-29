/// <reference types="@testing-library/jest-dom" />
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ThroughputSparkline } from './throughput-sparkline'

function lines(points: [number, number][]) {
  render(
    <ThroughputSparkline
      points={points}
      start={0}
      end={100}
      step={10}
      label="trend"
    />
  )
  return [
    ...screen
      .getByRole('img', { name: 'trend' })
      .querySelectorAll('[data-line]'),
  ].map((line) => line.getAttribute('d'))
}

describe('ThroughputSparkline', () => {
  it('places points in the period and scales them to the highest', () => {
    expect(
      lines([
        [0, 0],
        [10, 5],
        [20, 10],
      ])
    ).toEqual(['M0 46 L10 24 L20 2'])
  })

  it('leaves a gap where there is no data', () => {
    expect(
      lines([
        [0, 10],
        [10, 10],
        [50, 10],
        [60, 10],
      ])
    ).toEqual(['M0 2 L10 2', 'M50 2 L60 2'])
  })

  it('draws a point on its own and an idle service on the baseline', () => {
    expect(lines([[50, 0]])).toEqual(['M50 46 h0'])
  })
})
