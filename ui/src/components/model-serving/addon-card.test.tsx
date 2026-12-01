/// <reference types="@testing-library/jest-dom" />
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { AddonCard } from './addon-card'

const { invalidateQueries } = vi.hoisted(() => ({
  invalidateQueries: vi.fn(),
}))

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))
vi.mock('sonner', () => ({ toast: { success: vi.fn(), error: vi.fn() } }))
vi.mock('@tanstack/react-query', () => ({
  useQueryClient: () => ({ invalidateQueries }),
}))
vi.mock('@/hooks/use-cluster', () => ({
  useCluster: () => ({ currentCluster: 'dev' }),
}))
vi.mock('@/components/image-source-note', () => ({
  ImageSourceNote: () => null,
}))
vi.mock('@/components/chart-requirement', () => ({
  ChartRequirement: () => null,
}))

const chart = { name: 'fluid', version: '1.0.8' }
const installButton = () =>
  screen.getByRole('button', { name: 'modelServing.addons.install' })

function renderCard(props: Partial<Parameters<typeof AddonCard>[0]> = {}) {
  const install = vi.fn().mockResolvedValue({})
  render(
    <AddonCard
      name="fluid"
      installed={false}
      chart={chart}
      resourceName="Fluid"
      install={install}
      uninstall={vi.fn()}
      invalidates={['model-serving-fluid', 'model-serving-status']}
      {...props}
    />
  )
  return install
}

describe('AddonCard', () => {
  it('installs an Add-on and reads its queries again', async () => {
    const install = renderCard({ note: 'the CRD is already there' })

    expect(screen.getByText('modelServing.fluid.title')).toBeVisible()
    expect(screen.getByText('the CRD is already there')).toBeVisible()
    fireEvent.click(installButton())

    await waitFor(() => expect(install).toHaveBeenCalledOnce())
    await waitFor(() =>
      expect(invalidateQueries.mock.calls).toEqual([
        [{ queryKey: ['model-serving-fluid'] }],
        [{ queryKey: ['model-serving-status'] }],
      ])
    )
  })

  it.each([
    ['a chart that is missing', { chart: { name: 'fluid' } }],
    ['a blocker', { blocker: 'install the GPU Operator first' }],
    ['nothing left to install', { installDisabled: true }],
  ])('cannot be installed with %s', (_, props) => {
    renderCard(props)

    expect(installButton()).toBeDisabled()
  })

  it('shows an installed Add-on with its version and offers to uninstall it', () => {
    renderCard({ installed: true, version: '1.0.8' })

    expect(screen.getByText('modelServing.fluid.installed')).toBeVisible()
    expect(screen.getByText('1.0.8')).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'modelServing.addons.uninstall' })
    ).toBeEnabled()
  })
})
