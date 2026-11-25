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
  CONFIG_WRITE_FAILED: '配置写入失败',
  HISTORY_WRITE_FAILED: '采集历史写入失败',
  EVENT_WRITE_FAILED: '状态历史写入失败',
  HISTORY_READ_FAILED: '采集历史读取失败',
  EVENT_READ_FAILED: '状态历史读取失败',
  ARCHIVE_FAILED: '归档失败',
}
