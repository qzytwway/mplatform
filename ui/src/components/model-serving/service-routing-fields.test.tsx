/// <reference types="@testing-library/jest-dom" />
import { SERVICE_OPTIONS } from '@/test/engines'
import { fireEvent, render, screen } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import type { DeploymentMode } from '@/lib/api/model-serving'

import type { RoutingChoice } from './service-form'
import { ServiceRoutingFields } from './service-routing-fields'

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

const INSTALL_HINT = 'modelServing.services.inferencePoolInstall'
const NO_POOL = 'modelServing.services.routingBlockers.noInferencePool'
const IMAGES = { eppImage: '', proxyImage: '', sidecarImage: '' }

function renderFields({
  mode = 'single',
  routing = 'default',
  blocker,
  editing = false,
  onRoutingChange = () => {},
}: {
  mode?: DeploymentMode
  routing?: RoutingChoice
  blocker?: string
  editing?: boolean
  onRoutingChange?: (routing: RoutingChoice) => void
}) {
  render(
    <div className="grid">
      <ServiceRoutingFields
        mode={mode}
        routing={routing}
        onRoutingChange={onRoutingChange}
        images={IMAGES}
        onImagesChange={() => {}}
        defaults={SERVICE_OPTIONS.llmd}
        blocker={blocker}
        editing={editing}
      />
    </div>
  )
}

const routingSelect = () =>
  screen.getByLabelText('modelServing.services.routing')

// Opens the Radix Select from the keyboard, which jsdom supports.
function openRouting() {
  fireEvent.keyDown(routingSelect(), { key: 'Enter' })
  return screen.getByRole('option', {
    name: /modelServing\.services\.routings\.llm-d/,
  })
}

describe('ServiceRoutingFields', () => {
  beforeEach(() => {
    Element.prototype.scrollIntoView = vi.fn()
    Element.prototype.hasPointerCapture = vi.fn(() => false)
    Element.prototype.releasePointerCapture = vi.fn()
  })

  it('says how to install the InferencePool CRD when it is missing', () => {
    renderFields({ blocker: NO_POOL })

    const option = openRouting()
    expect(option).toHaveAttribute('aria-disabled', 'true')
    expect(option).toHaveTextContent(NO_POOL)
    expect(screen.getByText(INSTALL_HINT)).toBeInTheDocument()
  })

  it('locks PD to llm-d, its only routing', () => {
    renderFields({ mode: 'pd', routing: 'llm-d' })

    expect(routingSelect()).toBeDisabled()
    expect(routingSelect()).toHaveTextContent(
      'modelServing.services.routings.llm-d'
    )
  })

  it('offers llm-d once the cluster can run it', () => {
    const onRoutingChange = vi.fn()
    renderFields({ onRoutingChange })

    fireEvent.click(openRouting())

    expect(onRoutingChange).toHaveBeenCalledWith('llm-d')
    expect(screen.queryByText(INSTALL_HINT)).not.toBeInTheDocument()
  })

  it('locks the routing of a service being edited, whatever the cluster has', () => {
    renderFields({ routing: 'llm-d', blocker: NO_POOL, editing: true })

    expect(routingSelect()).toBeDisabled()
    expect(screen.queryByText(INSTALL_HINT)).not.toBeInTheDocument()
  })

  it.each([
    ['single', false],
    ['multi', false],
    ['pd', true],
  ] as const)(
    'asks for the routing proxy image in %s mode: %s',
    (mode, sidecar) => {
      renderFields({ mode, routing: 'llm-d' })

      expect(
        screen.getByLabelText('modelServing.services.llmdImages.eppImage')
      ).toHaveAttribute('placeholder', SERVICE_OPTIONS.llmd.eppImage)
      expect(
        screen.getByLabelText('modelServing.services.llmdImages.proxyImage')
      ).toHaveAttribute('placeholder', SERVICE_OPTIONS.llmd.proxyImage)
      expect(
        !!screen.queryByLabelText(
          'modelServing.services.llmdImages.sidecarImage'
        )
      ).toBe(sidecar)
    }
  )

  it('shows no llm-d images under the default routing', () => {
    renderFields({ mode: 'pd' })

    expect(
      screen.queryByLabelText('modelServing.services.llmdImages.eppImage')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('modelServing.services.llmdRouterNote')
    ).not.toBeInTheDocument()
  })
})

describe('ServiceRoutingFields in the node network', () => {
  it('says why llm-d cannot route a PD service there', () => {
    render(
      <ServiceRoutingFields
        mode="pd"
        routing="llm-d"
        onRoutingChange={() => {}}
        images={IMAGES}
        onImagesChange={() => {}}
        defaults={SERVICE_OPTIONS.llmd}
        hostNetworkConflict
      />
    )

    expect(
      screen.getByText('modelServing.services.llmdHostNetwork')
    ).toBeInTheDocument()
  })
})
