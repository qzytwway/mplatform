/// <reference types="@testing-library/jest-dom" />
import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { ChoiceGroup } from './choice-group'

const OPTIONS = [
  { value: 'single', label: 'Single node', description: 'One pod' },
  { value: 'multi', label: 'Multi-node' },
  { value: 'pd', label: 'PD', disabledReason: 'Not installed' },
]

const radio = (name: string) => screen.getByRole('radio', { name })

describe('ChoiceGroup', () => {
  it('names the group and its options, and reports a choice', () => {
    const onChange = vi.fn()
    render(
      <ChoiceGroup
        label="Mode"
        value="single"
        options={OPTIONS}
        onChange={onChange}
      />
    )

    expect(screen.getByRole('radiogroup', { name: 'Mode' })).toBeEnabled()
    expect(radio('Single node')).toBeChecked()
    expect(radio('Single node')).toHaveAccessibleDescription('One pod')

    fireEvent.click(radio('Multi-node'))
    expect(onChange).toHaveBeenCalledExactlyOnceWith('multi')
  })

  it('says why an option cannot be chosen', () => {
    render(
      <ChoiceGroup
        label="Mode"
        value="single"
        options={OPTIONS}
        onChange={() => {}}
      />
    )

    expect(radio('PD')).toBeDisabled()
    expect(radio('PD')).toHaveAccessibleDescription('Not installed')
    expect(screen.getByText('Not installed')).toBeVisible()
  })

  it('shows only the choice made when it is locked', () => {
    render(
      <ChoiceGroup
        label="Mode"
        value="multi"
        options={OPTIONS}
        onChange={() => {}}
        locked
      />
    )

    expect(screen.getAllByRole('radio')).toEqual([radio('Multi-node')])
    expect(radio('Multi-node')).toBeDisabled()
  })
})
