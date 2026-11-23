export type Protocol = 'TCP' | 'MODBUS_TCP' | 'MQTT' | 'OPC_UA'
export type Fields = Record<string, unknown>

export interface Point {
  id: string
  remark?: string
  unit?: string
  storeHistory?: boolean
  transformType?: 'float32' | 'float64'
  samplingInterval?: number
  config: Fields
}
export interface Channel {
  id?: string
  protocol: Protocol
  config: Fields
  properties: Point[]
}
export interface Device {
  id?: string
  gatewayId: string
  remark?: string
  communication: Channel[]
}
export interface Configuration {
  name: string
  gatewayId: string
  reportInterval: number
  devices: Device[]
}
export interface ConfigView {
  version: number
  config: Configuration
}

export interface DraftView extends ConfigView {
  hasDraft: boolean
}
export interface Sample {
  deviceId: string
  propertyId: string
  timestamp: number
  code?: string
  value?: number
  transformType?: 'float64'
}
export interface Latest extends Sample {
  reportedAt: number
}
export interface State {
  status: string
  timestamp: number
}
export interface Issue extends State {
  deviceId: string
  communicationId: string
}
export interface Runtime {
  timestamp: number
  version: number
  status: {
    deviceTotal: number
    connectionTotal: number
    propertyTotal: number
    connectionIssues: Issue[]
    storage: { configDatabase: State; collectionDatabase: State }
  }
}
export interface Status {
  gatewayId: string
  connection: 'unknown' | 'online' | 'offline'
  version: number
  runtime: Runtime | null
  deviceTotal: number
}
export type HistoryRecord = Sample

export interface StatusRecord {
  gatewayId: string
  timestamp: number
  version: number
  status: {
    deviceTotal: number
    connectionTotal: number
    propertyTotal: number
    connectionIssues: Omit<Issue, 'timestamp'>[]
    storage: Record<string, string>
  }
}
export interface EventRecord {
  gatewayId: string | null
  eventId: string
  type: string
  occurredAt: number
  receivedAt: number
  storedAt: number
  deviceId: string | null
  propertyId: string | null
  details: Fields
}
export interface Page<T> {
  list: T[]
  page: number
  pageSize: number
  total: number
}

export class ApiError extends Error {
  constructor(
    public code: number,
    message: string,
  ) {
    super(message)
  }
}

export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch('/api' + path, {
    credentials: 'same-origin',
    ...init,
    headers: init?.body
      ? { 'Content-Type': 'application/json', ...init.headers }
      : init?.headers,
  })
  const envelope = await response.json().catch(() => null)
  if (!response.ok || envelope?.code !== 200) {
    if (
      response.status === 401 &&
      path !== '/management/login' &&
      path !== '/management/session'
    ) {
      window.dispatchEvent(new Event('monitoring:expired'))
    }
    throw new ApiError(response.status, envelope?.message ?? '服务暂不可用')
  }
  return envelope.data as T
}
export const pathFor = (gateway: string) =>
  '/gateway/' + encodeURIComponent(gateway)
export const messageFor = (error: unknown) =>
  error instanceof Error ? error.message : '操作失败'
export const dateTime = (time: number) =>
  time ? new Date(time).toLocaleString('zh-CN', { hour12: false }) : '—'

export const protocolName: Record<Protocol, string> = {
  TCP: 'TCP',
  MODBUS_TCP: 'Modbus TCP',
  MQTT: 'MQTT',
  OPC_UA: 'OPC UA',
}
export const stateName: Record<string, string> = {
  OK: '正常',
  UNKNOWN: '待确认',
  online: '在线',
  offline: '离线',
  unknown: '待连接',
  CONNECTION_ERROR: '连接异常',
  SUBSCRIPTION_ERROR: '订阅异常',
  TIMEOUT: '连接或响应超时',
  PROTOCOL_ERROR: '协议异常',
  DECODE_ERROR: '解码失败',
  CONVERSION_ERROR: '转换失败',
  OUT_OF_RANGE: '超出有效范围',
  PROTOCOL_QUALITY_BAD: '协议质量异常',
  FRAME_TOO_LARGE: '报文超长',
  CONFIG_WRITE_FAILED: '配置写入失败',
  HISTORY_WRITE_FAILED: '采集历史写入失败',
  EVENT_WRITE_FAILED: '状态历史写入失败',
  HISTORY_READ_FAILED: '采集历史读取失败',
  EVENT_READ_FAILED: '状态历史读取失败',
  ARCHIVE_FAILED: '归档失败',
}

export interface Session {
  username: string
}

export interface GatewayInfo {
  gatewayId: string
  instanceId: string
  name: string
  status: Status
}
