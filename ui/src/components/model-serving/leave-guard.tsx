import { useEffect, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'
import { useBlocker } from 'react-router-dom'

import { ConfirmDialog } from './confirm-dialog'

// LeaveGuard asks before a form that was changed is left, within the app or by
// reloading or closing the page, where the browser asks in its own words.
export function LeaveGuard({
  changed,
  saved,
}: {
  changed: boolean
  // Set once the form is saved. A ref, so that the page can move on at once.
  saved: RefObject<boolean>
}) {
  const { t } = useTranslation()
  const blocker = useBlocker(() => changed && !saved.current)

  useEffect(() => {
    if (!changed) return
    const ask = (event: BeforeUnloadEvent) => {
      if (!saved.current) event.preventDefault()
    }
    window.addEventListener('beforeunload', ask)
    return () => window.removeEventListener('beforeunload', ask)
  }, [changed, saved])

  return (
    <ConfirmDialog
      open={blocker.state === 'blocked'}
      onOpenChange={(open) => !open && blocker.reset?.()}
      title={t('modelServing.services.leave.title')}
      description={t('modelServing.services.leave.description')}
      cancelLabel={t('modelServing.services.leave.stay')}
      confirmLabel={t('modelServing.services.leave.confirm')}
      onConfirm={() => blocker.proceed?.()}
      isPending={false}
    />
  )
}
