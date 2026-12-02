import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'

import type { ServiceStatus } from './service-health'

const STYLES: Record<ServiceStatus, { badge: string; dot: string }> = {
  notReady: {
    badge: 'border-destructive/40 text-destructive',
    dot: 'bg-destructive',
  },
  attention: { badge: 'border-warning/40 text-warning', dot: 'bg-warning' },
  ok: { badge: 'text-muted-foreground', dot: 'bg-success' },
  stopped: { badge: 'text-muted-foreground', dot: 'bg-muted-foreground' },
}

export function ServiceStatusBadge({ status }: { status: ServiceStatus }) {
  const { t } = useTranslation()
  return (
    <Badge variant="outline" className={STYLES[status].badge}>
      <span className={`size-1.5 rounded-full ${STYLES[status].dot}`} />
      {t(`modelServing.workbench.status.${status}`)}
    </Badge>
  )
}
