/// <reference types="@testing-library/jest-dom" />
import { useState, type ComponentProps } from 'react'
import { act, fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { CheckedInput } from './field-error'
import { QUANTITY_PATTERN } from './service-form'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, options?: object) =>
      options ? `${key} ${JSON.stringify(options)}` : key,
  }),
}))

const error = (key: string) => `modelServing.services.fieldErrors.${key}`

function Field({
  initial = '',
  ...props
}: Partial<ComponentProps<typeof CheckedInput>> & { initial?: string }) {
  const [value, setValue] = useState(initial)
  return (
    <CheckedInput
      id="field"
      aria-label="field"
      value={value}
      onChange={(event) => setValue(event.target.value)}
      {...props}
    />
  )
}

const check = () =>
  act(() => {
    screen.getByLabelText<HTMLInputElement>('field').form!.checkValidity()
  })

describe('CheckedInput', () => {
  it.each([
    [{ required: true }, error('missing')],
    [
      { type: 'number', min: 2, initial: '1' },
      `${error('tooSmall')} {"min":2}`,
    ],
    [
      { type: 'number', max: 100, initial: '101' },
      `${error('tooLarge')} {"max":100}`,
    ],
    [{ type: 'number', min: 0, initial: '1.5' }, error('integer')],
    [
      { type: 'number', min: 0, step: 0.01, initial: '0.123' },
      `${error('step')} {"step":0.01}`,
    ],
    [{ pattern: '[a-z]*', formatRule: 'letters', initial: '1' }, 'letters'],
  ])('says why %o is rejected', (props, message) => {
    render(
      <form>
        <Field {...props} />
      </form>
    )
    expect(screen.queryByText(message)).not.toBeInTheDocument()

    check()
    const input = screen.getByLabelText('field')
    expect(input).toHaveAttribute('aria-invalid', 'true')
    expect(input).toHaveAccessibleDescription(message)
  })

  it.each([
    [{ tooLong: true }, `${error('tooLong')} {"max":5}`],
    // The browser also calls text that is not a number missing.
    [{ badInput: true, valueMissing: true }, error('notNumber')],
  ])('reads the verdict %o, which jsdom does not give', (verdict, message) => {
    render(<Field maxLength={5} />)
    const input = screen.getByLabelText('field')
    Object.defineProperty(input, 'validity', { value: verdict })

    fireEvent.invalid(input)
    expect(input).toHaveAccessibleDescription(message)
  })

  it('replaces the browser bubble and moves to the first rejected field', () => {
    render(
      <form>
        <Field id="ok" aria-label="ok" initial="a" required />
        <Field required />
        <Field id="later" aria-label="later" required />
      </form>
    )
    const input = screen.getByLabelText('field')

    expect(fireEvent.invalid(input)).toBe(false)
    check()
    expect(input).toHaveFocus()
    expect(screen.getAllByText(error('missing'))).toHaveLength(2)
  })

  it('clears the error when the value or the rule changes', () => {
    const field = (max: number) => (
      <form>
        <Field type="number" initial="200" max={max} />
      </form>
    )
    const { rerender } = render(field(100))
    const input = screen.getByLabelText('field')

    check()
    fireEvent.change(input, { target: { value: '300' } })
    expect(input).not.toHaveAttribute('aria-invalid')

    check()
    expect(input).toHaveAttribute('aria-invalid', 'true')
    rerender(field(1000))
    expect(input).not.toHaveAttribute('aria-invalid')
  })

  it('keeps a hint of the field in its description', () => {
    render(
      <form>
        <Field aria-describedby="hint" required />
        <p id="hint">hint</p>
      </form>
    )
    check()
    expect(screen.getByLabelText('field')).toHaveAccessibleDescription(
      `hint ${error('missing')}`
    )
  })
})

describe('QUANTITY_PATTERN', () => {
  // As the browser compiles a pattern.
  const accepts = (value: string) =>
    new RegExp(`^(?:${QUANTITY_PATTERN})$`, 'v').test(value)

  it.each([
    ['', ' ', '8', '500m', '32Gi', '1.5', '1e3', '1E3', '1E', '+2', '.5'],
    ['5.', '1e-3', '1e+3', '100k', '2M', '1Ki', '10n', '10u', ' 8 ', '0.10'],
  ])('accepts what the backend does: %s', (...values) => {
    expect(values.filter((value) => !accepts(value))).toEqual([])
  })

  it('rejects what the backend does', () => {
    const values = ['0', '0Gi', '-1', '32GB', '32 Gi', '1K', '8核', 'abc', '.']
    expect(values.filter(accepts)).toEqual([])
  })
})
