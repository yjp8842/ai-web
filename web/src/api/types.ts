// Types of the portal BFF API (/api/v1). They mirror bff/internal/portal.

export type LayerKey = 'vm' | 'inference' | 'app'
export type LayerStatus = 'running' | 'starting' | 'stopping' | 'stopped' | 'failed' | 'missing'
export type Fit = 'ok' | 'tight' | 'no' | 'unknown'

export interface ApiError {
  code: string
  message: string
  details?: Record<string, unknown>
}

export interface Meta {
  traceId: string
  mode?: 'api' | 'mock'
  total?: number
  limit?: number
  offset?: number
}

export interface GPU {
  model: string
  count: number
  memoryGB: number
}

export interface SpecInfo {
  id: string
  provider: string
  region: string
  name: string
  vCPU: number
  memoryGiB: number
  gpu?: GPU
  costPerHour: number
  availability: string
  /** Spec IDs tried in order when this one is out of stock in every zone. */
  fallbacks?: string[]
}

export interface Layer {
  key: LayerKey
  label: string
  status: LayerStatus
  component: string
  detail?: string
  port?: number
  deploymentId?: string
  phase?: string
  error?: string
}

export interface Endpoint {
  kind: 'model-api' | 'app'
  url?: string
  available: boolean
  apiKind?: string
  apiKeyMasked?: string
  portsOpened: boolean
  runtimeId?: string
  modelId?: string
  artifactId?: string
  /** The name the model API expects in "model" (artifact ref). */
  modelName?: string
  modelTasks?: string[]
  appName?: string
}

export interface Service {
  id: string
  name: string
  description: string
  nsId: string
  infraId: string
  nodeId: string
  csp: string
  region: string
  zone?: string
  publicIp?: string
  privateIp?: string
  createdAt?: string
  managedBy?: string
  spec?: SpecInfo
  layers: Layer[]
  overall: { label: string; badge: string }
  endpoints: Endpoint[] | null
  busy: boolean
}

export interface Instance {
  infraId: string
  nodeId: string
  csp: string
  region: string
  status: LayerStatus
  rawStatus: string
  publicIp?: string
  createdAt?: string
  spec?: SpecInfo
  stack: string
  serviceId?: string
  managedBy?: string
}

export interface Connection {
  name: string
  provider: string
  region: string
  zone?: string
  location?: string
  verified: boolean
}

export interface Runtime {
  id: string
  image: string
  port: number
  healthPath: string
  apiBasePath: string
}

export interface ArtifactRuntime {
  runtimeId: string
  args?: string[]
  verifiedAt?: string
}

export interface Artifact {
  id: string
  source: string
  ref: string
  format: string
  precision?: string
  parameters?: string
  sizeGiB?: number
  runtimes: ArtifactRuntime[]
  deployable: boolean
}

export interface FitResult {
  fit: Fit
  requiredGiB?: number
  gpuGiB?: number
  ratio?: number
  reason: string
}

export interface Model {
  id: string
  name: string
  publisher?: string
  parameters?: string
  tasks: string[]
  inputModalities: string[]
  contextLength?: number
  origin?: string
  deployable: boolean
  artifacts: Artifact[]
  fits?: Record<string, FitResult>
}

export interface App {
  name: string
  versions: { version: number; ports: number[]; createdAt: string }[]
  /** Runtimes the application can use; none means any. */
  runtimes?: string[]
}

export interface Step {
  key: string
  label: string
  status: 'wait' | 'busy' | 'done' | 'failed'
  detail?: string
  /** Framework the step goes through (AI-Infra FW, AI-App FW). */
  via?: string
  phase?: string
  currentTask?: string
  deploymentId?: string
  startedAt?: string
  finishedAt?: string
}

export interface Task {
  id: string
  serviceId: string
  /** The name the portal shows for the service (the entered name for portal-made ones). */
  serviceName?: string
  kind: string
  status: 'running' | 'succeeded' | 'failed'
  steps: Step[]
  currentStep: number
  error?: string
  createdAt: string
  finishedAt?: string
}

export interface Status {
  /** BFF mode: api (through AI-API) or mock (BFF alone). */
  mode: 'api' | 'mock'
  /** AI-API's own mode and whether it lets writes through. */
  aiApi?: { mode: 'mock' | 'live'; actions: boolean }
  aiApiError?: string
  namespace: string
  aiApp?: {
    dryRun: boolean
    openPorts: boolean
    semaphore: { reachable: boolean; authenticated: boolean; version: string }
    tumblebug: { reachable: boolean; message: string }
  }
  aiAppError?: string
  tumblebug?: { ready: boolean; initialized: boolean; message: string }
  tumblebugError?: string
}

export interface LogStep {
  playbook: string
  status: string
  output: string[]
}

export interface Logs {
  id: string
  status: string
  nodes: { status: string; steps: LogStep[] }[]
}

export interface CreateServiceRequest {
  name: string
  description: string
  specId: string
  modelId: string
  artifactId: string
  runtimeId: string
  appName?: string
  appVersion?: number
  appSecret?: string
}
