import { useAuth } from '@/contexts/auth-context'
import { CircleSlash, Settings } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'

import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'

type UnavailableKind = 'prometheus' | 'alertmanager' | 'logs' | 'dashboards'

// Messages the backend returns when a data source has no URL configured, or
// the dashboards' chart is not in the local chart repository.
const NOT_CONFIGURED_MESSAGES = [
  'Prometheus client not available',
  'Alertmanager is not configured',
  'chart is not in the local chart directory',
]

const SETTINGS_LINKS: Record<UnavailableKind, { tab: string; label: string }> =
  {
    prometheus: {
      tab: 'monitoring',
      label: 'observability.unavailable.configureMonitoring',
    },
    dashboards: {
      tab: 'monitoring',
      label: 'observability.unavailable.configureMonitoring',
    },
    alertmanager: {
      tab: 'clusters',
      label: 'observability.unavailable.configure',
    },
    logs: { tab: 'logging', label: 'observability.unavailable.configureLogs' },
  }

interface ObservabilityUnavailableProps {
  kind: UnavailableKind
  error?: Error | null
  className?: string
}

export function ObservabilityUnavailable({
  kind,
  error,
  className,
}: ObservabilityUnavailableProps) {
  const { t } = useTranslation()
  const { user } = useAuth()
  const notConfigured =
    !error ||
    NOT_CONFIGURED_MESSAGES.some((message) => error.message.includes(message))
  const forbidden = error?.message.includes('does not have permission')
  const isAdmin = user?.roles?.some((role) => role.name === 'admin')

  return (
    <div
      className={cn(
        'flex flex-col items-center gap-3 rounded-xl border border-dashed px-6 py-14 text-center',
        className
      )}
    >
      <CircleSlash className="size-8 text-muted-foreground" />
      <h2 className="text-base font-semibold">
        {notConfigured
          ? t(`observability.unavailable.${kind}.title`)
          : forbidden
            ? t('observability.unavailable.forbidden')
            : t('observability.unavailable.failed')}
      </h2>
      <p className="max-w-lg text-sm text-muted-foreground">
        {notConfigured
          ? t(`observability.unavailable.${kind}.description`)
          : error?.message}
      </p>
      {notConfigured && isAdmin && (
        <Button asChild variant="outline" size="sm">
          <Link to={`/settings?tab=${SETTINGS_LINKS[kind].tab}`}>
            <Settings />
            {t(SETTINGS_LINKS[kind].label)}
          </Link>
        </Button>
      )}
    </div>
  )
}
