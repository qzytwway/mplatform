import { useQuery } from '@tanstack/react-query'
import { ArrowLeft } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link, useSearchParams } from 'react-router-dom'

import {
  getInferenceServiceRequest,
  useServedModels,
  useServiceOptions,
} from '@/lib/api/model-serving'
import { MODEL_SERVING_PATHS } from '@/lib/model-serving-paths'
import { translateError } from '@/lib/utils'
import { usePageTitle } from '@/hooks/use-page-title'
import { Skeleton } from '@/components/ui/skeleton'
import { ServiceConfigForm } from '@/components/model-serving/service-config-form'
import {
  copyFormValues,
  defaultFormValues,
} from '@/components/model-serving/service-form'

export function ServiceCreatePage() {
  const { t } = useTranslation()
  usePageTitle(t('modelServing.services.createTitle'))
  // The service to copy. Its cluster is in the address, so that switching
  // clusters keeps the form.
  const [params] = useSearchParams()
  const cluster = params.get('cluster') ?? ''
  const namespace = params.get('namespace') ?? ''
  const from = params.get('from') ?? ''
  const copying = !!cluster && !!namespace && !!from
  const { data: source, error: sourceError } = useQuery({
    queryKey: ['model-serving-service-request', cluster, namespace, from],
    queryFn: () => getInferenceServiceRequest(cluster, namespace, from),
    enabled: copying,
    gcTime: 0,
    retry: false,
  })
  const { data: models, error: modelsError } = useServedModels()
  const { data: options, error } = useServiceOptions()
  const engine = options?.engines.find((item) => item.name === source?.runtime)

  const copy =
    source && options && engine && models
      ? { initial: copyFormValues(source, engine, models.items), options }
      : undefined
  const copyError = copying && !copy && (sourceError ?? error ?? modelsError)

  const describe = () => {
    if (copyError) return t('modelServing.services.copyFailed', { name: from })
    if (copying) return t('modelServing.services.copiedFrom', { name: from })
    return t('modelServing.services.createDescription')
  }

  const renderForm = () => {
    if (copying) {
      if (copy)
        return (
          <ServiceConfigForm initial={copy.initial} options={copy.options} />
        )
      if (copyError)
        return (
          <div className="space-y-2 text-sm">
            <p className="text-destructive">{translateError(copyError, t)}</p>
            <Link
              to={MODEL_SERVING_PATHS.serviceCreate}
              className="underline underline-offset-2 hover:text-foreground"
            >
              {t('modelServing.services.startBlank')}
            </Link>
          </div>
        )
      return <Skeleton className="h-96 w-full rounded-2xl" />
    }
    // A blank form starts from the first Engine's defaults.
    if (options)
      return (
        <ServiceConfigForm
          initial={defaultFormValues(options.engines[0])}
          options={options}
        />
      )
    if (error)
      return (
        <p className="text-sm text-destructive">{translateError(error, t)}</p>
      )
    return <Skeleton className="h-96 w-full rounded-2xl" />
  }

  return (
    <div data-soft-ground className="flex flex-col gap-4">
      <Link
        to={MODEL_SERVING_PATHS.services}
        className="inline-flex w-fit items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      >
        <ArrowLeft className="h-4 w-4" />
        {t('modelServing.services.title')}
      </Link>
      <div>
        <h1 className="text-2xl font-bold">
          {t('modelServing.services.createTitle')}
        </h1>
        <p className="mt-1 text-sm text-muted-foreground">{describe()}</p>
      </div>
      {renderForm()}
    </div>
  )
}
