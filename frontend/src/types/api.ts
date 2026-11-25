export type Protocol = 'TCP' | 'MODBUS_TCP' | 'MQTT' | 'OPC_UA'
export type Fields = Record<string, unknown>

export interface Point {
  id: string
  remark?: string
  unit?: string
  displayScale?: number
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

export interface Session {
  username: string
}

export interface GatewayInfo {
  gatewayId: string
  instanceId: string
  name: string
  status: Status
}

export type GatewaySummary = {
  gatewayId: string
  name: string
  status: {
    connection: string
    device_total: number
    connection_total: number
    property_total: number
    property_unknown: number
    property_issues: number
    connection_unknown: number
    connection_issues: number
    config_database: string
    collection_database: string
    log_file: string
  }
}
