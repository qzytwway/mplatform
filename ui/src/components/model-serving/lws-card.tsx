import { useTranslation } from 'react-i18next'

import {
  installLWS,
  uninstallLWS,
  useModelServingStatus,
} from '@/lib/api/model-serving'
import { useCluster } from '@/hooks/use-cluster'

import { AddonCard } from './addon-card'

export function LWSCard() {
  const { t } = useTranslation()
  const { currentCluster } = useCluster()
  const { data: status } = useModelServingStatus()

  if (!status || !currentCluster) return null

  return (
    <AddonCard
      name="lws"
      installed={status.installed}
      chart={status.chart}
      version={status.chart.version}
      resourceName="LeaderWorkerSet"
      install={() => installLWS(currentCluster)}
      uninstall={() => uninstallLWS(currentCluster)}
      invalidates={['model-serving-status']}
      note={status.lws ? t('modelServing.lws.crdPresent') : undefined}
    />
  )
}
