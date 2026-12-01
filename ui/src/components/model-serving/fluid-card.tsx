import { useTranslation } from 'react-i18next'

import {
  installFluid,
  uninstallFluid,
  useFluidStatus,
} from '@/lib/api/model-serving'
import { useCluster } from '@/hooks/use-cluster'

import { AddonCard } from './addon-card'

export function FluidCard() {
  const { t } = useTranslation()
  const { currentCluster } = useCluster()
  const { data: status } = useFluidStatus()

  if (!status || !currentCluster) return null

  return (
    <AddonCard
      name="fluid"
      installed={status.installed}
      chart={status.chart}
      version={status.chart.version}
      resourceName="Fluid"
      install={() => installFluid(currentCluster)}
      uninstall={() => uninstallFluid(currentCluster)}
      invalidates={['model-serving-fluid']}
      note={status.crd ? t('modelServing.fluid.crdPresent') : undefined}
    />
  )
}
