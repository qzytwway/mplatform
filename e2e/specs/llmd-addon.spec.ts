import { expect, test } from '@playwright/test'

import { authFile } from '../env'
import { crdInstalled, kubeContext, kubectl, waitFor } from '../helpers/kube'
import { expectJSON, ModelServingAPI } from '../helpers/model-serving'

// The platform names a cluster imported from a kubeconfig after its context.
const clusterName = kubeContext
const definitions = [
  'httproutes.gateway.networking.k8s.io',
  'gateways.gateway.networking.k8s.io',
  'inferencepools.inference.networking.k8s.io',
]
const pool = `apiVersion: inference.networking.k8s.io/v1
kind: InferencePool
metadata:
  name: llmd-addon-e2e
  namespace: default
spec:
  targetPorts:
    - number: 8000
  selector:
    matchLabels:
      app: llmd-addon-e2e
  endpointPickerRef:
    name: llmd-addon-e2e
    port:
      number: 9002
`
// Definitions the cluster got from elsewhere are not the suite's to remove.
const definedElsewhere = definitions.filter(crdInstalled)

let api: ModelServingAPI
// Whether the test installed the add-on, which is then the suite's to remove.
let installed = false

async function uninstalled() {
  const status = await api.llmdStatus()
  return status.installed ? undefined : true
}

test.describe('llm-d add-on', () => {
  test.beforeAll(async ({ playwright }, testInfo) => {
    const request = await playwright.request.newContext({
      baseURL: testInfo.project.use.baseURL,
      storageState: authFile,
    })
    api = new ModelServingAPI(request, clusterName)
  })

  test.beforeEach(async () => {
    installed = false
    test.skip(
      definedElsewhere.length > 0,
      `the cluster already defines ${definedElsewhere.join(', ')}`
    )
    await expectJSON(await api.installLLMD(), 201)
    installed = true
  })

  // Removes what the test installed, and nothing a cluster had before it.
  test.afterEach(async () => {
    if (!installed) return
    if (crdInstalled(definitions[2])) {
      kubectl(['delete', '-f', '-', '--ignore-not-found'], { input: pool })
    }
    await api.uninstallLLMD()
    await waitFor('the llm-d release to be removed', uninstalled)
  })

  test.afterAll(async () => {
    await api?.request.dispose()
  })

  test('defines what llm-d routes through from the local chart', async () => {
    const again = await api.installLLMD()
    expect(again.status(), await again.text()).toBe(409)

    expect(definitions.filter(crdInstalled)).toEqual(definitions)
    expect(await api.llmdStatus()).toEqual({
      gatewayAPI: true,
      inferencePool: true,
      installed: true,
      chart: {
        name: 'llm-d-crds',
        version: '1.6.2-mplatform.1',
        testedVersion: '1.6.2-mplatform.1',
      },
    })

    await expectJSON(await api.uninstallLLMD(), 200)
    await waitFor('the definitions to be removed', () =>
      definitions.some(crdInstalled) ? undefined : true
    )
  })

  test('keeps the definitions while an InferencePool exists', async () => {
    kubectl(['apply', '-f', '-'], { input: pool })

    const refused = await api.uninstallLLMD()

    expect(refused.status(), await refused.text()).toBe(409)
    expect(definitions.filter(crdInstalled)).toEqual(definitions)
  })
})
