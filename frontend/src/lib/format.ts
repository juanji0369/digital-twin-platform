import type { Protocol } from '@/types/api'

export const dateTime = (time: number) =>
  time ? new Date(time).toLocaleString('zh-CN', { hour12: false }) : '—'

export const protocolName: Record<Protocol, string> = {
  TCP: 'TCP Server',
  TCP_CLIENT: 'TCP Client',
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
  COLLECTION_DB_PERMISSION_DENIED: '补传缓存访问被拒绝',
  COLLECTION_DB_READ_ONLY: '补传缓存只读',
  COLLECTION_DB_DISK_FULL: '补传缓存磁盘已满',
  COLLECTION_DB_LOCKED: '补传缓存被占用',
  COLLECTION_DB_CORRUPTED: '补传缓存损坏',
  COLLECTION_DB_INCOMPATIBLE: '补传缓存格式不兼容',
  COLLECTION_DB_OPEN_ERROR: '补传缓存打开失败',
  COLLECTION_DB_WRITE_ERROR: '补传缓存写入失败',
}
