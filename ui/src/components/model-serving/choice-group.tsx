import { useId, type ReactNode } from 'react'
import { IconCheck } from '@tabler/icons-react'

import { cn } from '@/lib/utils'

export interface Choice<T extends string> {
  value: T
  label: string
  description?: string
  picture?: ReactNode
  // Why the option cannot be chosen, if it cannot.
  disabledReason?: string
}

interface ChoiceGroupProps<T extends string> {
  // The group's accessible name.
  label: string
  value: T
  options: Choice<T>[]
  onChange: (value: T) => void
  // Cards show a description and a picture; segments only the label.
  look?: 'cards' | 'segments'
  // Shows only the choice made, which cannot change.
  locked?: boolean
  className?: string
}

// ChoiceGroup is a radio group whose options are all in view. Native radios
// bring the arrow keys and the form semantics.
export function ChoiceGroup<T extends string>({
  label,
  value,
  options,
  onChange,
  look = 'cards',
  locked = false,
  className,
}: ChoiceGroupProps<T>) {
  const id = useId()
  const cards = look === 'cards'
  const shown = locked
    ? options.filter((option) => option.value === value)
    : options

  return (
    <fieldset
      role="radiogroup"
      aria-label={label}
      disabled={locked}
      className={cn(
        'min-w-0',
        cards ? 'grid gap-3' : 'flex h-9 gap-1 rounded-lg bg-muted p-1',
        className
      )}
    >
      {shown.map((option) => {
        const { description, disabledReason, picture } = option
        const optionId = `${id}-${option.value}`
        const detail = disabledReason ?? description
        const checked = option.value === value
        return (
          <label
            key={option.value}
            className={cn(
              'relative min-w-0 transition-colors has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-ring',
              locked || disabledReason
                ? 'cursor-not-allowed'
                : 'cursor-pointer',
              cards
                ? 'flex flex-col gap-1 rounded-xl p-4'
                : 'flex flex-1 items-center justify-center rounded-md px-3 text-sm',
              cards &&
                (checked
                  ? 'bg-primary text-primary-foreground'
                  : disabledReason
                    ? 'bg-muted text-muted-foreground'
                    : 'bg-muted hover:bg-accent'),
              !cards &&
                (checked
                  ? 'bg-card font-semibold shadow-xs dark:bg-foreground/15'
                  : disabledReason
                    ? 'text-muted-foreground/60'
                    : 'text-muted-foreground hover:text-foreground')
            )}
          >
            <input
              type="radio"
              name={id}
              value={option.value}
              checked={checked}
              onChange={() => onChange(option.value)}
              disabled={!!disabledReason}
              aria-labelledby={`${optionId}-label`}
              aria-describedby={detail ? `${optionId}-detail` : undefined}
              className="sr-only"
            />
            {cards && checked && (
              <IconCheck
                className="absolute top-3 right-3 size-4"
                aria-hidden
              />
            )}
            {cards && picture}
            <span
              id={`${optionId}-label`}
              className={cn(
                'min-w-0',
                cards ? 'pr-5 text-sm font-semibold break-words' : 'truncate'
              )}
            >
              {option.label}
            </span>
            {detail && (
              <span
                id={`${optionId}-detail`}
                className={cn(
                  cards ? 'text-xs' : 'sr-only',
                  checked ? 'opacity-80' : 'text-muted-foreground'
                )}
              >
                {detail}
              </span>
            )}
          </label>
        )
      })}
    </fieldset>
  )
}
