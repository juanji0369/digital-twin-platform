import { MonoText, Panel } from '@/components/ui'
import type { TableColumnsType } from 'antd'
import { dateTime, stateName } from '@/lib/format'
import type { EventRecord, HistoryRecord, StatusRecord } from '@/types/api'
import { TrendChart } from '@/components/common/trend-chart'

const storageNames: Record<string, string> = {
  configDatabase: '配置库',
  collectionDatabase: '业务库',
  logFile: '日志文件',
}
export function HistoryTrends({ items }: { items: HistoryRecord[] }) {
  const groups = new Map<string, HistoryRecord[]>()
  for (const item of items) {
    const id = item.propertyId
    const group = groups.get(id) ?? []
    group.push(item)
    groups.set(id, group)
  }
  return (
    <Panel
      as="section"
      className="[&>header]:border-b [&>header]:border-(--line) [&>header]:px-4 [&>header]:py-3"
    >
      <header>
        <h2 className="text-lg font-semibold wrap-anywhere">历史趋势</h2>
      </header>
      {[...groups].map(([id, rows]) => (
        <details
          className="space-y-2 border-b border-(--line) p-4 last:border-b-0"
          key={id}
          open={groups.size === 1}
        >
          <summary className="cursor-pointer font-medium">
            {id} · {rows.length} 条
          </summary>
          <TrendChart samples={rows} />
        </details>
      ))}
    </Panel>
  )
}
export const historyColumns: TableColumnsType<HistoryRecord> = [
  { title: '采集时间', dataIndex: 'timestamp', render: dateTime },
  { title: '设备', dataIndex: 'deviceId' },
  { title: '功能', dataIndex: 'propertyId' },
  {
    title: '读数',
    key: 'reading',
    render: (_, sample) =>
      sample.code ? (
        <span className="text-red-800">
          {stateName[sample.code] ?? sample.code}
        </span>
      ) : (
        <MonoText>{sample.value}</MonoText>
      ),
  },
]

export function historyRowKey(sample: HistoryRecord) {
  return JSON.stringify([sample.deviceId, sample.propertyId, sample.timestamp])
}

export const statusColumns: TableColumnsType<StatusRecord> = [
  { title: '快照生成时间', dataIndex: 'timestamp', render: dateTime },
  { title: '版本', dataIndex: 'version' },
  {
    title: '设备 / 连接 / 功能',
    key: 'totals',
    render: (_, { status }) =>
      `${status.deviceTotal} / ${status.connectionTotal} / ${status.propertyTotal}`,
  },
  {
    title: '连接问题',
    key: 'issues',
    render: (_, { status }) =>
      status.connectionIssues.length
        ? status.connectionIssues.map((issue) => (
            <div key={JSON.stringify([issue.deviceId, issue.communicationId])}>
              {issue.communicationId} ·{' '}
              {stateName[issue.status] ?? issue.status}
            </div>
          ))
        : '无',
  },
  {
    title: '存储状态',
    key: 'storage',
    render: (_, { status }) =>
      Object.entries(status.storage).map(([key, value]) => (
        <div key={key}>
          {storageNames[key] ?? key} · {stateName[value] ?? value}
        </div>
      )),
  },
]

export function statusRows(items: StatusRecord[]) {
  const occurrences = new Map<string, number>()
  return items.map((item) => {
    // 快照不对外返回事件 ID，同一毫秒也可能有多个快照。
    const snapshot = JSON.stringify(item)
    const count = (occurrences.get(snapshot) ?? 0) + 1
    occurrences.set(snapshot, count)
    return { ...item, key: `${snapshot}:${count}` }
  })
}

const eventLabels: Record<string, string> = {
  'gateway.status': '网关状态',
  'app.operation': '用户操作',
  'app.error': '运行报错',
}

export const eventColumns: TableColumnsType<EventRecord> = [
  { title: '发生时间', dataIndex: 'occurredAt', render: dateTime },
  {
    title: '事件类型',
    dataIndex: 'type',
    render: (type: string) => eventLabels[type] ?? type,
  },
  {
    title: '对象',
    key: 'target',
    render: (_, event) =>
      [event.gatewayId, event.deviceId, event.propertyId]
        .filter(Boolean)
        .join(' / ') || '—',
  },
  {
    title: '事件内容',
    key: 'details',
    render: (_, event) => (
      <details>
        <summary className="cursor-pointer font-medium">查看详情</summary>
        <pre className="mt-2 max-w-[45ch] overflow-x-auto rounded-md bg-(--canvas) p-2 text-xs">
          {JSON.stringify(event.details, null, 2)}
        </pre>
      </details>
    ),
  },
  { title: '接收时间', dataIndex: 'receivedAt', render: dateTime },
]
