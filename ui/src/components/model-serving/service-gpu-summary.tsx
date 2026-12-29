import type { ReactNode } from 'react'
import { IconAlertTriangle, IconCheck } from '@tabler/icons-react'
import { useTranslation } from 'react-i18next'

import type { GPUNode } from '@/lib/api/model-serving'

import type { ServiceFormValues } from './service-form'
import { gpuFit, gpuPlan, type GPUFit, type GPUPlan } from './service-gpu-plan'

// ServiceGPUSummary shows the GPUs a new service asks for and whether the
// free GPUs of the nodes it may run on fit them, the number that decides
// whether its pods start or keep waiting.
export function ServiceGPUSummary({
  values,
  nodes,
  failed = false,
}: {
  values: ServiceFormValues
  // Undefined while loading or after failing.
  nodes: GPUNode[] | undefined
  // The GPU nodes could not be read, so free GPUs are unknown.
  failed?: boolean
}) {
  const { t } = useTranslation()
  const plan = gpuPlan(values)
  const fit = nodes ? gpuFit(values, nodes) : undefined
  const vgpu = values.gpuType === 'vgpu'
  const empty = '—'

  return (
    <dl className="flex min-w-0 divide-x">
      <div className="flex flex-col pr-4">
        <dt className="text-xs text-muted-foreground">
          {vgpu
            ? t('modelServing.services.gpuSummary.vgpuTotal')
            : t('modelServing.services.gpuSummary.total')}
        </dt>
        <dd className="font-mono text-lg font-semibold tabular-nums">
          {plan ? plan.total : empty}
        </dd>
        <dd className="text-xs text-muted-foreground">
          {plan
            ? t('modelServing.services.gpuSummary.pods', { count: plan.pods })
            : ' '}
        </dd>
      </div>
      <div className="flex min-w-0 flex-col pl-4">
        <dt className="text-xs text-muted-foreground">
          {t('modelServing.services.gpuSummary.free')}
        </dt>
        <dd className="font-mono text-lg font-semibold tabular-nums">
          {fit ? fit.free : empty}
        </dd>
        <dd className="text-xs" aria-live="polite">
          <GPUFitNote plan={plan} fit={fit} failed={failed} vgpu={vgpu} />
        </dd>
      </div>
    </dl>
  )
}

// GPUFitNote says whether the pods fit the free GPUs, and what to change when
// they do not, or nothing until that is known.
export function GPUFitNote({
  plan,
  fit,
  failed,
  vgpu,
}: {
  plan: GPUPlan | undefined
  fit: GPUFit | undefined
  failed: boolean
  vgpu: boolean
}) {
  const { t } = useTranslation()
  const unit = vgpu ? 'vGPU' : 'GPU'
  // True whatever the nodes have, and allowed, as the backend allows it.
  if (plan?.total === 0)
    return <Warning>{t('modelServing.services.gpuSummary.noGPU')}</Warning>
  if (failed)
    return (
      <span className="text-muted-foreground">
        {t('modelServing.services.gpuSummary.unknown')}
      </span>
    )
  if (!plan || !fit) return null
  if (fit.fits)
    return (
      <span className="inline-flex items-start gap-1 text-muted-foreground">
        <IconCheck
          className="mt-0.5 size-3.5 shrink-0 text-success"
          aria-hidden
        />
        {t('modelServing.services.gpuSummary.fits', { unit })}
      </span>
    )
  if (fit.free === 0)
    return (
      <Warning>
        {t('modelServing.services.gpuSummary.noneFree', { unit })}
      </Warning>
    )
  return (
    <Warning>
      {t(
        `modelServing.services.gpuSummary.${fit.placeable === 0 ? 'noneFit' : 'partial'}`,
        {
          unit,
          mostFree: fit.mostFree,
          need: fit.unplacedNeed,
          placeable: fit.placeable,
          pods: plan.pods,
        }
      )}
    </Warning>
  )
}

// Amber marks the warning; the text stays ink to stay legible.
function Warning({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-start gap-1">
      <IconAlertTriangle
        className="mt-0.5 size-3.5 shrink-0 text-warning"
        aria-hidden
      />
      {children}
    </span>
  )
}
