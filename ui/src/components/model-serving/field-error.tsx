import { useState, type ComponentProps, type ReactNode } from 'react'
import type { TFunction } from 'i18next'
import { useTranslation } from 'react-i18next'

import { useDepsChanged } from '@/hooks/use-deps-changed'
import { Input } from '@/components/ui/input'

interface CheckedInputProps extends ComponentProps<typeof Input> {
  id: string
  // Says what the pattern accepts.
  formatRule?: string
  // Sits on the input's line, with the error below both.
  addon?: ReactNode
}

// CheckedInput keeps the browser's own checks, but says why it rejected the
// value under the field, in the language of the page, instead of in a bubble.
export function CheckedInput({
  formatRule = '',
  addon,
  ...props
}: CheckedInputProps) {
  const { t } = useTranslation()
  const { id, value, type, min, max, step, maxLength, pattern } = props
  const [error, setError] = useState<string>()
  // The verdict is on this value under these rules.
  if (useDepsChanged([value, type, min, max, step, maxLength, pattern]))
    setError(undefined)
  const errorId = `${id}-error`
  const input = (
    <Input
      {...props}
      onInvalid={(event) => {
        const field = event.currentTarget
        // Without its bubble the browser does not move to the field either.
        event.preventDefault()
        if (firstInvalid(field.form) === field) field.focus()
        setError(errorText(field.validity, props, formatRule, t))
      }}
      aria-invalid={!!error || undefined}
      aria-describedby={
        [props['aria-describedby'], error && errorId]
          .filter(Boolean)
          .join(' ') || undefined
      }
    />
  )

  return (
    <>
      {addon ? (
        <div className="flex gap-2">
          {input}
          {addon}
        </div>
      ) : (
        input
      )}
      {error && (
        <p id={errorId} className="text-xs text-destructive">
          {error}
        </p>
      )}
    </>
  )
}

const firstInvalid = (form: HTMLFormElement | null) =>
  Array.from(form?.elements ?? []).find(
    (item) =>
      item instanceof HTMLInputElement &&
      item.willValidate &&
      !item.validity.valid
  )

function errorText(
  validity: ValidityState,
  { min, max, step, maxLength }: CheckedInputProps,
  formatRule: string,
  t: TFunction
): string {
  const text = (reason: string, limit?: Record<string, unknown>) =>
    t(`modelServing.services.fieldErrors.${reason}`, limit)
  // Text that is not a number also counts as missing.
  if (validity.badInput) return text('notNumber')
  if (validity.valueMissing) return text('missing')
  if (validity.tooLong) return text('tooLong', { max: maxLength })
  if (validity.rangeUnderflow) return text('tooSmall', { min })
  if (validity.rangeOverflow) return text('tooLarge', { max })
  if (validity.stepMismatch)
    return step ? text('step', { step }) : text('integer')
  return formatRule
}
