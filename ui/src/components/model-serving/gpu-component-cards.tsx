import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  installGPUOperator,
  installHAMi,
  uninstallGPUOperator,
  uninstallHAMi,
  useGPUComponents,
} from '@/lib/api/model-serving'
import { useCluster } from '@/hooks/use-cluster'
import { Checkbox } from '@/components/ui/checkbox'

import { AddonCard } from './addon-card'

// The GPUs page lists nodes by what the components make of them.
const GPU_QUERIES = ['model-serving-gpu-components', 'model-serving-gpus']

export function GPUComponentCards() {
  const { t } = useTranslation()
  const { currentCluster } = useCluster()
  const { data: components } = useGPUComponents()
  const [driverPreinstalled, setDriverPreinstalled] = useState(false)

  if (!components || !currentCluster) return null

  return (
    <div className="grid items-start gap-4 lg:grid-cols-2">
      <AddonCard
        name="gpuOperator"
        installed={components.gpuOperator.installed}
        chart={components.gpuOperator.chart}
        version={components.gpuOperator.version}
        resourceName={components.gpuOperator.chart.name}
        invalidates={GPU_QUERIES}
        install={() => installGPUOperator(currentCluster, driverPreinstalled)}
        uninstall={() => uninstallGPUOperator(currentCluster)}
      >
        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <Checkbox
              id="gpu-operator-driver-preinstalled"
              checked={driverPreinstalled}
              onCheckedChange={(checked) =>
                setDriverPreinstalled(checked === true)
              }
            />
            <label
              htmlFor="gpu-operator-driver-preinstalled"
              className="text-sm"
            >
              {t('modelServing.gpuOperator.driverPreinstalled')}
            </label>
          </div>
          <p className="text-xs text-muted-foreground">
            {t('modelServing.gpuOperator.driverHint')}
          </p>
        </div>
      </AddonCard>
      <AddonCard
        name="hami"
        installed={components.hami.installed}
        chart={components.hami.chart}
        version={components.hami.version}
        resourceName={components.hami.chart.name}
        invalidates={GPU_QUERIES}
        install={() => installHAMi(currentCluster)}
        uninstall={() => uninstallHAMi(currentCluster)}
        blocker={
          components.gpuOperator.installed
            ? undefined
            : t('modelServing.hami.requiresGPUOperator')
        }
      />
    </div>
  )
}
