import { useTranslation } from 'react-i18next'

import {
  installLLMD,
  uninstallLLMD,
  useLLMDStatus,
} from '@/lib/api/model-serving'
import { useCluster } from '@/hooks/use-cluster'

import { AddonCard } from './addon-card'

export function LLMDCard() {
  const { t } = useTranslation()
  const { currentCluster } = useCluster()
  const { data: status } = useLLMDStatus()

  if (!status || !currentCluster) return null

  // Nothing is left to install when the cluster has both sets from
  // elsewhere.
  const definedElsewhere = status.gatewayAPI && status.inferencePool
  const defined = status.gatewayAPI || status.inferencePool

  return (
    <AddonCard
      name="llmd"
      installed={status.installed}
      chart={status.chart}
      version={status.chart.version}
      resourceName="llm-d"
      install={() => installLLMD(currentCluster)}
      uninstall={() => uninstallLLMD(currentCluster)}
      // The service form reads whether llm-d can be chosen from the status.
      invalidates={['model-serving-llmd', 'model-serving-status']}
      note={
        defined
          ? t(
              definedElsewhere
                ? 'modelServing.llmd.definedElsewhere'
                : 'modelServing.llmd.crdPresent'
            )
          : undefined
      }
      installDisabled={definedElsewhere}
    />
  )
}
