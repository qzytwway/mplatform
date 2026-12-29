import { useQuery } from '@tanstack/react-query'

import { useCluster } from '@/hooks/use-cluster'

import { apiClient } from '../api-client'
import { MODEL_SERVING_QUERIES } from './model-serving-refresh'
import type { ComponentChart } from './shared'

export type ModelType = 'chat' | 'embedding'
export type ModelSourceType = 'local' | 's3' | 'pvc' | 'dataset'
export type InferenceRuntime = 'vllm' | 'sglang'
export type DeploymentMode = 'single' | 'multi' | 'pd'
export type GPUMode = 'whole' | 'vgpu'

// VGPUSpec sizes each vGPU: memory in MiB or as a percentage of the GPU,
// cores as a percentage. Zero memory takes the whole GPU memory and zero
// cores sets no core limit.
export interface VGPUSpec {
  memory: number
  memoryPercentage: number
  cores: number
}

export interface ModelStorage {
  id: number
  endpoint: string
  bucket: string
  region: string
  accessKey: string
  downloaderImage: string
  createdAt: string
  updatedAt: string
}

export interface ModelStorageRequest {
  endpoint: string
  bucket: string
  region?: string
  accessKey: string
  secretKey?: string
  downloaderImage?: string
}

export interface ServedModel {
  id: number
  name: string
  type: ModelType
  sourceType: ModelSourceType
  claim: string
  dataset: string
  path: string
  description: string
  createdAt: string
  updatedAt: string
}

export interface ServedModelRequest {
  name: string
  type: ModelType
  sourceType: ModelSourceType
  claim?: string
  dataset?: string
  path: string
  description?: string
}

export interface InferenceService {
  name: string
  namespace: string
  model: string
  modelType: ModelType
  runtime: InferenceRuntime
  sourceType: ModelSourceType
  mode: DeploymentMode
  image: string
  gpuCount: number
  vgpu?: VGPUSpec
  groupSize: number
  roles: InferenceServiceRole[]
  ready: boolean
  stopped: boolean
  published: boolean
  endpoint: string
  createdAt: string
}

export interface InferenceServiceRole {
  name: string
  replicas: number
  readyReplicas: number
  // Serving with as many replicas as asked for.
  ready: boolean
  // Set on PD roles, which size their groups apart.
  groupSize?: number
  gpuCount?: number
  // Set on the engine roles of a stopped service: the replicas Start
  // brings back.
  restoreReplicas?: number
}

export interface InferencePod {
  name: string
  role: string
  groupIndex: number
  node: string
  phase: string
  ready: boolean
  restarts: number
  createdAt: string
  // The whole GPUs or vGPUs, following gpuMode, the pod holds or waits for.
  // Unset on pods that request none and on finished ones.
  gpus?: number
  gpuMode?: GPUMode
}

export interface InferenceServiceDetail extends InferenceService {
  pods: InferencePod[]
  deployment?: DeploymentConfig | null
  // Set on single and multi-node services created before their
  // LeaderWorkerSet got a headless Service per group; they never get ready.
  sharedSubdomain?: boolean
  // False for services created before their request was recorded.
  editable?: boolean
}

// DeploymentConfig is read back from the pod templates of a service's
// workload and router.
export interface DeploymentConfig {
  roles: RoleConfig[]
  rdma: RDMAMode | 'none'
  // Set in PD mode only.
  transferBackend?: string
  ibDevices?: string
  // Set on services the llm-d Router routes, which every PD service is.
  routing?: Routing
}

export interface RoleConfig {
  name: string
  replicas: number
  groupSize?: number
  // The leader and worker templates of groups that have both, otherwise the
  // one template all pods use.
  pods: PodConfig[]
}

export interface PodConfig {
  role?: 'leader' | 'worker'
  image: string
  command: string[]
  args: string[]
  env: ConfigEnvVar[]
  resources: ResourceQuantity[]
  hostNetwork: boolean
  privileged: boolean
  ipcLock: boolean
  networks?: string
  nodeSelector?: Record<string, string>
  tolerations?: Toleration[]
  priorityClassName?: string
}

// valueFrom describes where a variable without a value gets one, such as
// "fieldRef: status.podIP". Values of sensitive variables come masked.
export interface ConfigEnvVar {
  name: string
  value: string
  valueFrom?: string
}

export interface ResourceQuantity {
  name: string
  request?: string
  limit?: string
}

export interface ModelServingStatus {
  lws: boolean
  disaggregatedSet: boolean
  installed: boolean
  // The chart version of the installed release; chart is the local chart.
  version?: string
  chart: ComponentChart
  // llm-d routing needs the InferencePool CRD, which the llm-d add-on
  // installs.
  inferencePool: boolean
  // The RDMA resource every GPU node serves, which services that span nodes
  // get; empty when the cluster has none.
  rdmaResource: string
}

// How requests reach the serving pods: unset for the OpenAI Service; llm-d
// for the llm-d Router, which always routes PD disaggregation.
export type Routing = 'llm-d'

// The images of the llm-d Router; the routing proxy only runs on PD decode
// pods. Unset images run the platform's defaults.
export interface LLMDImages {
  eppImage?: string
  proxyImage?: string
  sidecarImage?: string
}

export interface CreateInferenceServiceRequest {
  name: string
  namespace: string
  modelId: number
  runtime: InferenceRuntime
  image: string
  mode: DeploymentMode
  replicas: number
  groupSize: number
  gpuCount: number
  cpu?: string
  memory?: string
  nodeName?: string
  extraArgs?: string[]
  env?: EnvVar[]
  pd?: {
    prefill: PDRoleRequest
    decode: PDRoleRequest
    // Left out of requests: it follows the cluster's network.
    transferBackend?: TransferBackend
    ibDevices?: string
  }
  vgpu?: VGPUSpec
  rdma?: RDMARequest
  // Place the inference pods; PD roles add their own.
  nodeSelector?: Record<string, string>
  tolerations?: Toleration[]
  priorityClassName?: string
  // Engine settings the backend passes under each runtime's flags; unset or
  // zero keeps the engine's default. A tool call parser turns tool calling on.
  contextLength?: number
  maxRunningRequests?: number
  gpuMemoryFraction?: number
  toolCallParser?: string
  reasoningParser?: string
  routing?: Routing
  llmd?: LLMDImages
}

export type TaintEffect = 'NoSchedule' | 'PreferNoSchedule' | 'NoExecute'

// A Kubernetes toleration: an empty operator means Equal, an empty effect
// matches every effect.
export interface Toleration {
  key?: string
  operator?: 'Equal' | 'Exists'
  value?: string
  effect?: TaintEffect | ''
  tolerationSeconds?: number
}

export type TransferBackend = 'mooncake' | 'mooncake-tcp' | 'nixl'

// The rules of an Engine the form follows, as the backend applies them.
export interface Engine {
  name: InferenceRuntime
  label: string
  defaultImage: string
  // The default image under PD disaggregation.
  pdImage: string
  transferBackends: TransferBackend[]
  // The transfer backend without an RDMA network, and with one.
  defaultTransfer: TransferBackend
  defaultRDMATransfer: TransferBackend
  // Each PD replica runs on one node.
  pdSingleNode: boolean
  // Prefill and decode must run the same image.
  pdSameImage: boolean
  // Groups of several nodes pipeline layers across them rather than split
  // tensors across every GPU.
  pipelineAcrossNodes: boolean
  // Placeholders for what prefill and decode commonly set.
  roleHints: Record<PDRole, { extraArgs: string; env: string }>
  toolCallParsers: ParserSuggestion[]
  reasoningParsers: ParserSuggestion[]
}

export type PDRole = 'prefill' | 'decode'

// A parser with the models it parses; models is empty for auto, whose label
// is translated.
export interface ParserSuggestion {
  value: string
  models: string
}

export type RDMAMode = 'device-plugin' | 'host'

// Empty image, cpu and memory keep the service's; env follows the service's
// and overrides variables of the same name, nodeSelector overrides labels of
// the same key and tolerations add to the service's.
export interface PDRoleRequest {
  replicas: number
  groupSize: number
  gpuCount: number
  extraArgs?: string[]
  image?: string
  cpu?: string
  memory?: string
  env?: EnvVar[]
  nodeSelector?: Record<string, string>
  tolerations?: Toleration[]
}

export interface RDMARequest {
  mode: RDMAMode
  resource?: string
  resourceCount?: number
  networks?: string
}

export interface EnvVar {
  name: string
  value: string
}

export type ScaleInferenceServiceRequest =
  | { replicas: number }
  | {
      prefillReplicas: number
      decodeReplicas: number
    }

export interface GPUNode {
  name: string
  product: string
  mode: GPUMode
  // capacity, allocatable and allocated count whole GPUs or vGPUs, following
  // the mode.
  capacity: number
  allocatable: number
  allocated: number
  ready: boolean
}

export interface GPUComponent {
  installed: boolean
  // The chart version of the installed release; chart is the local chart.
  version?: string
  chart: ComponentChart
}

export interface GPUComponents {
  gpuOperator: GPUComponent
  hami: GPUComponent
}

const BASE = '/admin/model-serving'
const SERVICES_REFRESH_MS = 10000

export function clusterPath(cluster: string | null, path: string) {
  return `${BASE}/clusters/${encodeURIComponent(cluster ?? '')}${path}`
}

export function useModelStorage() {
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.storage],
    queryFn: () =>
      apiClient.get<{ storage: ModelStorage | null }>(`${BASE}/storage`),
  })
}

export function saveModelStorage(request: ModelStorageRequest) {
  return apiClient.put<ModelStorage>(`${BASE}/storage`, request)
}

export function deleteModelStorage() {
  return apiClient.delete<{ message: string }>(`${BASE}/storage`)
}

export function useServedModels() {
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.models],
    queryFn: () => apiClient.get<{ items: ServedModel[] }>(`${BASE}/models`),
  })
}

export interface ModeRule {
  chatOnly: boolean
  // The least nodes of a Replica and GPUs of each node; 0 under PD
  // disaggregation, whose Roles size their own groups.
  minGroupSize: number
  minGPUCount: number
}

// The Engines a service can run and the limits the backend checks requests
// against, which only change with the backend.
export interface ServiceOptions {
  engines: Engine[]
  maxNameLength: number
  maxPDNameLength: number
  maxPDRoleReplicas: number
  // What each Deployment Mode allows.
  modes: Record<DeploymentMode, ModeRule>
  // Whether llm-d routing is kept to chat Models.
  llmdChatOnly: boolean
  minGPUMemoryFraction: number
  // The images the llm-d Router runs unless others are given.
  llmd: Required<LLMDImages>
}

export function useServiceOptions() {
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.serviceOptions],
    queryFn: () => apiClient.get<ServiceOptions>(`${BASE}/service-options`),
    staleTime: Infinity,
  })
}

export function createServedModel(request: ServedModelRequest) {
  return apiClient.post<ServedModel>(`${BASE}/models`, request)
}

export function updateServedModel(id: number, request: ServedModelRequest) {
  return apiClient.put<ServedModel>(`${BASE}/models/${id}`, request)
}

export function deleteServedModel(id: number) {
  return apiClient.delete<{ message: string }>(`${BASE}/models/${id}`)
}

export function useModelServingStatus() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.status, currentCluster],
    queryFn: () =>
      apiClient.get<ModelServingStatus>(clusterPath(currentCluster, '/status')),
    enabled: !!currentCluster,
  })
}

export function installLWS(cluster: string) {
  return apiClient.post<{ message: string }>(clusterPath(cluster, '/lws'), {})
}

export function uninstallLWS(cluster: string) {
  return apiClient.delete<{ message: string }>(clusterPath(cluster, '/lws'))
}

// llm-d routes through the Gateway API and the InferencePool, which the
// cluster may also have from elsewhere.
export interface LLMDStatus {
  gatewayAPI: boolean
  inferencePool: boolean
  installed: boolean
  // The chart version of the installed release; chart is the local chart.
  version?: string
  chart: ComponentChart
}

export function useLLMDStatus() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.llmd, currentCluster],
    queryFn: () =>
      apiClient.get<LLMDStatus>(clusterPath(currentCluster, '/llmd')),
    enabled: !!currentCluster,
  })
}

export function installLLMD(cluster: string) {
  return apiClient.post<{ message: string }>(clusterPath(cluster, '/llmd'), {})
}

export function uninstallLLMD(cluster: string) {
  return apiClient.delete<{ message: string }>(clusterPath(cluster, '/llmd'))
}

// Fluid serves the Datasets that inference services in other namespaces read
// models from through references to them.
export interface FluidStatus {
  crd: boolean
  installed: boolean
  // The chart version of the installed release; chart is the local chart.
  version?: string
  chart: ComponentChart
}

export function useFluidStatus() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.fluid, currentCluster],
    queryFn: () =>
      apiClient.get<FluidStatus>(clusterPath(currentCluster, '/fluid')),
    enabled: !!currentCluster,
  })
}

// A Fluid Dataset of the current cluster that models can be kept in.
export interface FluidDataset {
  namespace: string
  name: string
  phase: string
}

export function useFluidDatasets() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.datasets, currentCluster],
    queryFn: () =>
      apiClient.get<{ items: FluidDataset[] }>(
        clusterPath(currentCluster, '/datasets')
      ),
    enabled: !!currentCluster,
  })
}

export function installFluid(cluster: string) {
  return apiClient.post<{ message: string }>(clusterPath(cluster, '/fluid'), {})
}

export function uninstallFluid(cluster: string) {
  return apiClient.delete<{ message: string }>(clusterPath(cluster, '/fluid'))
}

export function useInferenceServices() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.services, currentCluster],
    queryFn: () =>
      apiClient.get<{ items: InferenceService[] }>(
        clusterPath(currentCluster, '/services')
      ),
    enabled: !!currentCluster,
    refetchInterval: SERVICES_REFRESH_MS,
  })
}

function servicePath(cluster: string | null, namespace: string, name: string) {
  return clusterPath(
    cluster,
    `/services/${encodeURIComponent(namespace)}/${encodeURIComponent(name)}`
  )
}

export function useInferenceService(namespace: string, name: string) {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.services, currentCluster, namespace, name],
    queryFn: () =>
      apiClient.get<InferenceServiceDetail>(
        servicePath(currentCluster, namespace, name)
      ),
    enabled: !!currentCluster && !!namespace && !!name,
    refetchInterval: SERVICES_REFRESH_MS,
    retry: false,
  })
}

export function scaleInferenceService(
  cluster: string,
  namespace: string,
  name: string,
  request: ScaleInferenceServiceRequest
) {
  return apiClient.put<InferenceService>(
    `${servicePath(cluster, namespace, name)}/scale`,
    request
  )
}

// Stop takes every engine role to zero replicas; Start brings back the
// counts it had.
export function setInferenceServiceRunning(
  cluster: string,
  namespace: string,
  name: string,
  running: boolean
) {
  return apiClient.put<InferenceService>(
    `${servicePath(cluster, namespace, name)}/${running ? 'start' : 'stop'}`,
    {}
  )
}

export function setInferenceServicePublished(
  cluster: string,
  namespace: string,
  name: string,
  published: boolean
) {
  return apiClient.put<InferenceService>(
    `${servicePath(cluster, namespace, name)}/publish`,
    { published }
  )
}

export function createInferenceService(
  cluster: string,
  request: CreateInferenceServiceRequest
) {
  return apiClient.post<InferenceService>(
    clusterPath(cluster, '/services'),
    request
  )
}

// What creating a service from request would make: the YAML of each object,
// with storage credentials masked, and how each role is deployed.
export interface InferenceServicePreview {
  resources: { path: string; content: string }[]
  deployment: DeploymentConfig
}

export function previewInferenceService(
  cluster: string,
  request: CreateInferenceServiceRequest
) {
  return apiClient.post<InferenceServicePreview>(
    clusterPath(cluster, '/services/preview'),
    request
  )
}

// The request a service was created or last edited with, with its current
// replicas, which the edit form starts from.
export function getInferenceServiceRequest(
  cluster: string,
  namespace: string,
  name: string
) {
  return apiClient.get<CreateInferenceServiceRequest>(
    `${servicePath(cluster, namespace, name)}/request`
  )
}

// Name, namespace, runtime, mode and model stay as they are, and so do the
// replicas, which scaling changes.
export function updateInferenceService(
  cluster: string,
  namespace: string,
  name: string,
  request: CreateInferenceServiceRequest
) {
  return apiClient.put<InferenceService>(
    servicePath(cluster, namespace, name),
    request
  )
}

export function deleteInferenceService(
  cluster: string,
  namespace: string,
  name: string
) {
  return apiClient.delete<{ message: string }>(
    servicePath(cluster, namespace, name)
  )
}

export function useGPUNodes() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.gpus, currentCluster],
    queryFn: () =>
      apiClient.get<{ items: GPUNode[] }>(clusterPath(currentCluster, '/gpus')),
    enabled: !!currentCluster,
  })
}

export function setGPUNodeMode(cluster: string, node: string, mode: GPUMode) {
  return apiClient.put<{ message: string }>(
    clusterPath(cluster, `/gpus/${encodeURIComponent(node)}/mode`),
    { mode }
  )
}

export function useGPUComponents() {
  const { currentCluster } = useCluster()
  return useQuery({
    queryKey: [MODEL_SERVING_QUERIES.gpuComponents, currentCluster],
    queryFn: () =>
      apiClient.get<GPUComponents>(
        clusterPath(currentCluster, '/gpu-components')
      ),
    enabled: !!currentCluster,
  })
}

export function installGPUOperator(
  cluster: string,
  driverPreinstalled: boolean
) {
  return apiClient.post<{ message: string }>(
    clusterPath(cluster, '/gpu-operator'),
    { driverPreinstalled }
  )
}

export function uninstallGPUOperator(cluster: string) {
  return apiClient.delete<{ message: string }>(
    clusterPath(cluster, '/gpu-operator')
  )
}

export function installHAMi(cluster: string) {
  return apiClient.post<{ message: string }>(clusterPath(cluster, '/hami'), {})
}

export function uninstallHAMi(cluster: string) {
  return apiClient.delete<{ message: string }>(clusterPath(cluster, '/hami'))
}
