import { useTranslation } from 'react-i18next'

export interface SubmitFailure {
  action: 'preview' | 'create' | 'save'
  // As the server gave it.
  message: string
}

// SubmitError keeps why a submission failed in view until the next one.
export function SubmitError({ failure }: { failure: SubmitFailure }) {
  const { t } = useTranslation()
  return (
    <div
      role="alert"
      className="max-h-40 w-full min-w-0 overflow-y-auto text-sm break-words"
    >
      <p className="font-semibold text-destructive">
        {t(`modelServing.services.submitFailed.${failure.action}`)}
      </p>
      <p>{failure.message}</p>
    </div>
  )
}
