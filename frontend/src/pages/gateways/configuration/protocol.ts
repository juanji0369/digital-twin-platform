import type {
  Channel,
  Configuration,
  CollectionRequest,
  Fields,
  Point,
  Protocol,
} from '@/types/api'

export type Field = {
  key: string
  label: string
  kind?: 'number' | 'secret'
  choices?: string[]
  showWhen?: (values: Fields) => boolean
  required?: boolean | ((values: Fields) => boolean)
}

const typed = {
  key: 'dataType',
  label: '数据类型',
  required: true,
  choices: [
    'text',
    'int16',
    'uint16',
    'int32',
    'uint32',
    'float32',
    'int64',
    'uint64',
    'float64',
  ],
}
const order: Field = {
  key: 'byteOrder',
  label: '字节序',
  required: (values) => Boolean(values.dataType && values.dataType !== 'text'),
  choices: [
    'AB',
    'BA',
    'ABCD',
    'BADC',
    'CDAB',
    'DCBA',
    'ABCDEFGH',
    'BADCFEHG',
    'GHEFCDAB',
    'HGFEDCBA',
  ],
}
const rangeFields: Field[] = [
  { key: 'validRange.min', label: '有效最小值', kind: 'number' },
  { key: 'validRange.max', label: '有效最大值', kind: 'number' },
]
const bytes: Field[] = [
  { key: 'byteFrom', label: '起始字节', kind: 'number', required: true },
  { key: 'byteTo', label: '结束字节', kind: 'number', required: true },
  typed,
  order,
]
const hasMQTTClientCertificate = (values: Fields) =>
  Boolean(read(values, 'tls.certificate') || read(values, 'tls.key'))
const hasOPCUASecurity = (values: Fields) =>
  values.securityMode === 'Sign' || values.securityMode === 'SignAndEncrypt'
const usesOPCUACertificateAuth = (values: Fields) =>
  read(values, 'auth.type') === 'certificate'

const framingFields: Field[] = [
  {
    key: 'framing.mode',
    label: '分帧模式',
    choices: ['delimiter', 'fixedLength'],
    required: true,
  },
  { key: 'framing.delimiter', label: '分隔符', required: true },
  {
    key: 'framing.frameLength',
    label: '固定帧长度',
    kind: 'number',
    required: true,
  },
  {
    key: 'framing.maxFrameLength',
    label: '最大帧长度',
    kind: 'number',
    required: true,
  },
]

export function requestFields(protocol: Protocol): Field[] {
  const interval: Field = {
    key: 'samplingInterval',
    label: '请求采样间隔 (ms)',
    kind: 'number',
    required: true,
  }
  if (protocol === 'TCP_CLIENT')
    return [
      interval,
      { key: 'requestHex', label: '请求字节', required: true },
      ...framingFields,
    ]
  if (protocol === 'MODBUS_TCP')
    return [
      interval,
      ...[
        ['slaveId', '从站地址'],
        ['functionCode', '功能码'],
        ['startAddress', '起始地址'],
        ['quantity', '读取数量'],
      ].map(([key, label]): Field => ({
        key,
        label,
        kind: 'number',
        required: true,
      })),
    ]
  return [interval]
}
export function canPoll(protocol: Protocol) {
  return (
    protocol === 'MODBUS_TCP' ||
    protocol === 'TCP_CLIENT' ||
    protocol === 'OPC_UA'
  )
}
export function canSubscribe(protocol: Protocol) {
  return protocol === 'TCP' || protocol === 'MQTT' || protocol === 'OPC_UA'
}
export function newRequest(protocol: Protocol, id: string): CollectionRequest {
  const request: CollectionRequest = {
    id,
    samplingInterval: 1000,
    properties: [],
  }
  if (protocol === 'MODBUS_TCP')
    return {
      ...request,
      slaveId: 1,
      functionCode: 3,
      startAddress: 0,
      quantity: 1,
    }
  if (protocol === 'TCP_CLIENT')
    return {
      ...request,
      framing: { mode: 'delimiter', delimiter: '\n', maxFrameLength: 128 },
    }
  return request
}

export function requestForSave(request: CollectionRequest): CollectionRequest {
  const { requestText, ...config } = request
  if (typeof requestText !== 'string') return config

  // 输入方式仅用于编辑，配置始终以十六进制保存请求字节。
  const hex = Array.from(new TextEncoder().encode(requestText), (byte) =>
    byte.toString(16).padStart(2, '0'),
  )
    .join('')
    .toUpperCase()
  if (hex) config.requestHex = hex
  else delete config.requestHex
  return config
}

export function allPoints(channel: Channel) {
  return [
    ...(channel.requests ?? []).flatMap((r) => r.properties),
    ...(channel.subscriptions ?? []),
  ]
}

export const connections: Record<Protocol, Field[]> = {
  TCP: [
    { key: 'deviceIp', label: '设备 IP', required: true },
    { key: 'devicePort', label: '设备来源端口', kind: 'number' },
    { key: 'keepaliveTimeMs', label: '保活间隔 (ms)', kind: 'number' },
    ...framingFields,
  ],
  TCP_CLIENT: [
    { key: 'host', label: '设备地址', required: true },
    { key: 'port', label: '设备监听端口', kind: 'number', required: true },
    { key: 'timeout', label: '超时 (ms)', kind: 'number', required: true },
  ],
  MODBUS_TCP: [
    { key: 'host', label: '主机', required: true },
    { key: 'port', label: '端口', kind: 'number', required: true },
    { key: 'timeout', label: '超时 (ms)', kind: 'number', required: true },
    { key: 'idleTimeout', label: '空闲超时 (ms)', kind: 'number' },
  ],
  MQTT: [
    { key: 'broker', label: 'Broker 地址', required: true },
    { key: 'clientId', label: '客户端 ID', required: true },
    { key: 'username', label: '用户名' },
    { key: 'password', label: '密码', kind: 'secret' },
    { key: 'timeout', label: '超时 (ms)', kind: 'number', required: true },
    { key: 'keepaliveTimeMs', label: '保活间隔 (ms)', kind: 'number' },
    { key: 'tls.ca', label: 'CA 文件位置' },
    {
      key: 'tls.certificate',
      label: '客户端证书文件位置',
      required: hasMQTTClientCertificate,
    },
    {
      key: 'tls.key',
      label: '客户端密钥文件位置',
      required: hasMQTTClientCertificate,
    },
  ],
  OPC_UA: [
    { key: 'endpoint', label: '端点地址', required: true },
    { key: 'timeout', label: '超时 (ms)', kind: 'number', required: true },
    {
      key: 'sessionTimeout',
      label: '会话超时 (ms)',
      kind: 'number',
      required: true,
    },
    {
      key: 'securityMode',
      label: '安全模式',
      choices: ['None', 'Sign', 'SignAndEncrypt'],
    },
    { key: 'securityPolicy', label: '安全策略', required: hasOPCUASecurity },
    { key: 'certificate', label: '客户端证书文件位置', required: hasOPCUASecurity },
    { key: 'key', label: '客户端密钥文件位置', required: hasOPCUASecurity },
    { key: 'tls.ca', label: '服务端证书文件位置' },
    {
      key: 'auth.type',
      label: '认证方式',
      choices: ['anonymous', 'username', 'certificate'],
    },
    {
      key: 'auth.username',
      label: '认证用户名',
      required: (values) => read(values, 'auth.type') === 'username',
    },
    { key: 'auth.password', label: '认证密码', kind: 'secret' },
    {
      key: 'auth.certificate',
      label: '认证证书文件位置',
      required: usesOPCUACertificateAuth,
    },
    {
      key: 'auth.key',
      label: '认证密钥文件位置',
      required: usesOPCUACertificateAuth,
    },
  ],
}
const tcpPointFields: Field[] = [
  ...bytes,
  { key: 'encoding', label: '文本编码', choices: ['utf-8'] },
  ...rangeFields,
]

export const points: Record<Protocol, Field[]> = {
  TCP: tcpPointFields,
  TCP_CLIENT: tcpPointFields,
  MODBUS_TCP: [
    { key: 'offset', label: '请求内偏移', kind: 'number', required: true },
    {
      ...typed,
      choices: [...typed.choices.filter((t) => t !== 'text'), 'bool'],
    },
    {
      ...order,
      required: (v) => v.dataType !== 'bool',
      showWhen: (v) => v.dataType !== 'bool',
    },
    ...rangeFields,
  ],
  MQTT: [
    { key: 'topic', label: '订阅主题', required: true },
    { key: 'qos', label: 'QoS', kind: 'number' },
    {
      key: 'payloadType',
      label: '载荷类型',
      choices: ['json', 'bytes'],
      required: true,
    },
    { key: 'valuePath', label: 'JSONPath', required: true },
    ...bytes,
    ...rangeFields,
  ],
  OPC_UA: [
    { key: 'nodeId', label: '节点 ID', required: true },
    { key: 'publishingInterval', label: '订阅发布间隔 (ms)', kind: 'number' },
    ...rangeFields,
  ],
}
const endpointFields: Record<
  Exclude<Protocol, 'TCP' | 'TCP_CLIENT'>,
  string[]
> = {
  MODBUS_TCP: ['host', 'port'],
  MQTT: ['broker', 'clientId'],
  OPC_UA: ['endpoint'],
}

export function communicationId(channel: Channel) {
  if (channel.protocol === 'TCP') {
    const { deviceIp, devicePort } = channel.config
    if (typeof deviceIp !== 'string' || !deviceIp) return channel.id
    if (devicePort == null) return 'TCP:' + deviceIp
    const host = deviceIp.includes(':') ? `[${deviceIp}]` : deviceIp
    return `TCP:${host}:${devicePort}`
  }
  if (channel.protocol === 'TCP_CLIENT') {
    const { host, port } = channel.config
    if (typeof host !== 'string' || !host || !port) return channel.id
    return `TCP_CLIENT:${host.includes(':') ? `[${host}]` : host}:${port}`
  }
  const parts = endpointFields[channel.protocol].map(
    (key) => channel.config[key],
  )
  if (parts.some((value) => !value)) return channel.id
  return [channel.protocol, ...parts].join(':')
}

export function defaultConnection(protocol: Protocol): Fields {
  switch (protocol) {
    case 'TCP':
      return {
        deviceIp: '127.0.0.1',
        framing: { mode: 'delimiter', delimiter: '\n', maxFrameLength: 128 },
      }
    case 'TCP_CLIENT':
      return {
        host: '127.0.0.1',
        timeout: 2000,
      }
    case 'MODBUS_TCP':
      return { host: '127.0.0.1', port: 1502, timeout: 2000 }
    case 'MQTT':
      return {
        broker: 'tcp://127.0.0.1:1883',
        clientId: 'client-' + crypto.randomUUID().slice(0, 8),
        timeout: 2000,
      }
    case 'OPC_UA':
      return {
        endpoint: 'opc.tcp://127.0.0.1:4840',
        securityMode: 'None',
        securityPolicy: 'None',
        auth: { type: 'anonymous' },
        timeout: 2000,
        sessionTimeout: 30000,
      }
  }
}

export function defaultPoint(
  protocol: Protocol,
  id: string = crypto.randomUUID(),
  functionCode?: unknown,
): Point {
  const config: Record<Protocol, Fields> = {
    TCP_CLIENT: {
      byteFrom: 0,
      byteTo: 1,
      dataType: 'text',
      encoding: 'utf-8',
    },
    TCP: { byteFrom: 0, byteTo: 1, dataType: 'text', encoding: 'utf-8' },
    MODBUS_TCP: {
      offset: 0,
      ...(functionCode === 1 || functionCode === 2
        ? { dataType: 'bool' }
        : { dataType: 'uint16', byteOrder: 'AB' }),
    },
    MQTT: {
      topic: 'devices/metrics',
      qos: 0,
      payloadType: 'json',
      valuePath: '$.value',
    },
    OPC_UA: { nodeId: 'ns=2;s=Value' },
  }
  return {
    id,
    transformType: 'float32',
    storeHistory: true,
    config: config[protocol],
  }
}

export function read(config: Fields, key: string): unknown {
  return key
    .split('.')
    .reduce<unknown>(
      (value, part) =>
        value != null && typeof value === 'object'
          ? (value as Fields)[part]
          : undefined,
      config,
    )
}
export function write(config: Fields, key: string, value: unknown): Fields {
  const [head, ...tail] = key.split('.')
  const next = { ...config }
  if (tail.length) {
    const group = write(
      (next[head] as Fields | undefined) ?? {},
      tail.join('.'),
      value,
    )
    // 清空最后一个子字段时，一起移除空对象，恢复留空时的配置结构。
    if (Object.keys(group).length) next[head] = group
    else delete next[head]
  } else if (value === undefined) delete next[head]
  else next[head] = value
  return next
}

export function editableConfig(config: Configuration): Configuration {
  const withoutEmptyGroups = (fields: Fields, groups: string[]) => {
    const next = { ...fields }
    for (const key of groups) {
      const value = next[key]
      if (
        value &&
        typeof value === 'object' &&
        !Array.isArray(value) &&
        !Object.keys(value).length
      )
        delete next[key]
    }
    return next
  }

  const cleanPoint = (point: Point) => ({
    ...point,
    config: withoutEmptyGroups(point.config, ['validRange']),
  })
  // 较早保存的草稿可能含有清空字段后残留的空对象。
  return {
    ...config,
    devices: config.devices.map((device) => ({
      ...device,
      communication: device.communication.map((channel) => ({
        ...channel,
        config: withoutEmptyGroups(channel.config, ['tls', 'auth', 'framing']),
        subscriptions: channel.subscriptions?.map(cleanPoint),
        requests: channel.requests?.map((r) => ({
          ...r,
          properties: r.properties.map(cleanPoint),
        })),
      })),
    })),
  }
}

export function display(value: unknown) {
  if (typeof value === 'string')
    return value
      .replaceAll('\r', '\\r')
      .replaceAll('\n', '\\n')
      .replaceAll('\t', '\\t')
  return typeof value === 'number' ? value : ''
}
export function visible(field: Field, values: Fields) {
  if (field.key === 'framing.delimiter')
    return read(values, 'framing.mode') === 'delimiter'
  if (field.key === 'framing.frameLength')
    return read(values, 'framing.mode') === 'fixedLength'
  if (field.showWhen) return field.showWhen(values)
  if (field.key === 'valuePath') return values.payloadType === 'json'
  if (values.payloadType === 'json' && bytes.includes(field)) return false
  return true
}
