/// <reference types="@testing-library/jest-dom" />
import { act, fireEvent, render, screen } from '@testing-library/react'
import { createMemoryRouter, RouterProvider } from 'react-router-dom'
import { describe, expect, it, vi } from 'vitest'

import { LeaveGuard } from './leave-guard'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

function renderGuard(changed: boolean, saved = false) {
  const router = createMemoryRouter(
    [
      {
        path: '/form',
        element: <LeaveGuard changed={changed} saved={{ current: saved }} />,
      },
      { path: '*', element: null },
    ],
    { initialEntries: ['/before', '/form'], initialIndex: 1 }
  )
  render(<RouterProvider router={router} />)
  return router
}

const click = (name: string) =>
  fireEvent.click(screen.getByRole('button', { name }))

// Whether the browser would ask before reloading or closing the page.
const reloadAsks = () =>
  !window.dispatchEvent(new Event('beforeunload', { cancelable: true }))

describe('LeaveGuard', () => {
  it('lets an unchanged form go', async () => {
    const router = renderGuard(false)
    expect(reloadAsks()).toBe(false)
    await act(() => router.navigate('/elsewhere'))
    expect(router.state.location.pathname).toBe('/elsewhere')
  })

  it('lets a saved form go', async () => {
    const router = renderGuard(true, true)
    expect(reloadAsks()).toBe(false)
    await act(() => router.navigate('/elsewhere'))
    expect(router.state.location.pathname).toBe('/elsewhere')
  })

  it('stays on a changed form, and asks again the next time', async () => {
    const router = renderGuard(true)
    expect(reloadAsks()).toBe(true)

    await act(() => router.navigate('/elsewhere'))
    expect(router.state.location.pathname).toBe('/form')
    click('modelServing.services.leave.stay')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    await act(() => router.navigate('/elsewhere'))
    expect(screen.getByRole('dialog')).toBeVisible()
  })

  it('goes where the reader was going, back included', async () => {
    const router = renderGuard(true)
    await act(() => router.navigate(-1))
    expect(router.state.location.pathname).toBe('/form')

    click('modelServing.services.leave.confirm')
    await vi.waitFor(() =>
      expect(router.state.location.pathname).toBe('/before')
    )
    expect(reloadAsks()).toBe(false)
  })
})
