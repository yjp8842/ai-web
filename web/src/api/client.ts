import type {
  App,
  Connection,
  CreateServiceRequest,
  Endpoint,
  Instance,
  LayerKey,
  Logs,
  Meta,
  Model,
  Runtime,
  Service,
  SpecInfo,
  Status,
  Task,
  ApiError,
} from './types'

/** An error response from the BFF, or a network failure (code NETWORK). */
export class BffError extends Error {
  code: string
  status: number
  traceId?: string

  constructor(status: number, err: ApiError, traceId?: string) {
    super(err.message)
    this.code = err.code
    this.status = status
    this.traceId = traceId
  }
}

interface Envelope<T> {
  data: T
  meta: Meta
  error: ApiError | null
}

async function request<T>(method: string, path: string, body?: unknown, headers?: Record<string, string>): Promise<{ data: T; meta: Meta }> {
  let res: Response
  try {
    res = await fetch(`/api/v1${path}`, {
      method,
      headers: { Accept: 'application/json', ...(body ? { 'Content-Type': 'application/json' } : {}), ...headers },
      body: body ? JSON.stringify(body) : undefined,
    })
  } catch {
    throw new BffError(0, { code: 'NETWORK', message: '포털 백엔드(BFF)에 연결할 수 없습니다' })
  }
  let env: Envelope<T>
  try {
    env = (await res.json()) as Envelope<T>
  } catch {
    throw new BffError(res.status, { code: 'BAD_RESPONSE', message: `백엔드 응답을 읽지 못했습니다 (HTTP ${res.status})` })
  }
  if (!res.ok || env.error) {
    throw new BffError(res.status, env.error ?? { code: 'HTTP', message: `HTTP ${res.status}` }, env.meta?.traceId)
  }
  return { data: env.data, meta: env.meta }
}

const get = <T,>(path: string) => request<T>('GET', path)

type ModelParams = { q?: string; specId?: string; runtimeId?: string; verified?: boolean; deployable?: boolean; limit?: number; offset?: number }

function models(p: ModelParams) {
  const qs = new URLSearchParams()
  if (p.q) qs.set('q', p.q)
  if (p.specId) qs.set('specId', p.specId)
  if (p.runtimeId) qs.set('runtimeId', p.runtimeId)
  if (p.verified !== undefined) qs.set('verified', String(p.verified))
  if (p.deployable !== undefined) qs.set('deployable', String(p.deployable))
  qs.set('limit', String(p.limit ?? 50))
  if (p.offset) qs.set('offset', String(p.offset))
  return get<Model[]>(`/catalog/models?${qs.toString()}`)
}

/** The whole filtered catalog: reads page after page (at most 1000 a call)
 * until meta.total is reached. */
async function allModels(p: Omit<ModelParams, 'limit' | 'offset'>) {
  const first = await models({ ...p, limit: 1000 })
  const data = [...first.data]
  const total = first.meta.total ?? data.length
  while (data.length < total) {
    const next = await models({ ...p, limit: 1000, offset: data.length })
    if (next.data.length === 0) break
    data.push(...next.data)
  }
  return { data, meta: { ...first.meta, total, limit: data.length, offset: 0 } }
}

export const api = {
  status: () => get<Status>('/status'),
  connections: (provider?: string) => get<Connection[]>(`/connections${provider ? `?provider=${encodeURIComponent(provider)}` : ''}`),
  specs: () => get<SpecInfo[]>('/catalog/specs'),
  runtimes: () => get<Runtime[]>('/catalog/runtimes'),
  models,
  allModels,
  apps: () => get<App[]>('/catalog/apps'),
  services: () => get<Service[]>('/services'),
  service: (id: string) => get<Service>(`/services/${encodeURIComponent(id)}`),
  endpoints: (id: string) => get<Endpoint[]>(`/services/${encodeURIComponent(id)}/endpoints`),
  /** The whole inference API key; only on request, never in the endpoint list. */
  apiKey: (id: string) => request<{ apiKey: string }>('POST', `/services/${encodeURIComponent(id)}/api-key`),
  logs: (id: string, tail = 40) => get<Logs[]>(`/services/${encodeURIComponent(id)}/logs?tail=${tail}`),
  instances: () => get<Instance[]>('/instances'),
  tasks: (serviceId?: string) => get<Task[]>(`/tasks${serviceId ? `?serviceId=${encodeURIComponent(serviceId)}` : ''}`),
  task: (id: string) => get<Task>(`/tasks/${encodeURIComponent(id)}`),
  createService: (req: CreateServiceRequest, idempotencyKey: string) =>
    request<Task>('POST', '/services', req, { 'Idempotency-Key': idempotencyKey }),
  layer: (id: string, layer: LayerKey, action: 'start' | 'stop') =>
    request<Task>('POST', `/services/${encodeURIComponent(id)}/layers/${layer}/${action}`),
  all: (id: string, action: 'start' | 'stop') => request<Task>('POST', `/services/${encodeURIComponent(id)}/${action}-all`),
  /** Deletes a service the portal made: deployments down, VM terminated and removed. */
  deleteService: (id: string) => request<Task>('DELETE', `/services/${encodeURIComponent(id)}`),
}

export function errorText(e: unknown): string {
  if (e instanceof BffError) return e.traceId ? `${e.message} (trace ${e.traceId})` : e.message
  return e instanceof Error ? e.message : String(e)
}
