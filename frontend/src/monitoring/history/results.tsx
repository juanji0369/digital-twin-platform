import { dateTime, stateName } from '@/monitoring/api'
import type { EventRecord, HistoryRecord, StatusRecord } from '@/monitoring/api'
import { TrendChart } from '@/monitoring/chart'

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
    <section className="surface query-results">
      <header>
        <h2>历史趋势</h2>
      </header>
      {[...groups].map(([id, rows]) => (
        <details className="trend-group" key={id} open={groups.size === 1}>
          <summary>
            {id} · {rows.length} 条
          </summary>
          <TrendChart samples={rows} />
        </details>
      ))}
    </section>
  )
}
export function HistoryRows({ items }: { items: HistoryRecord[] }) {
  return (
    <table>
      <thead>
        <tr>
          <th>采集时间</th>
          <th>设备</th>
          <th>功能</th>
          <th>读数</th>
        </tr>
      </thead>
      <tbody>
        {items.map((s) => (
          <tr key={JSON.stringify([s.deviceId, s.propertyId, s.timestamp])}>
            <td>{dateTime(s.timestamp)}</td>
            <td>{s.deviceId}</td>
            <td>{s.propertyId}</td>
            <td>
              {s.code ? (
                <span className="signal fault">
                  {stateName[s.code] ?? s.code}
                </span>
              ) : (
                <span className="mono">{s.value}</span>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
export function StatusRows({ items }: { items: StatusRecord[] }) {
  return (
    <table>
      <thead>
        <tr>
          <th>快照生成时间</th>
          <th>版本</th>
          <th>设备 / 连接 / 功能</th>
          <th>连接问题</th>
          <th>存储状态</th>
        </tr>
      </thead>
      <tbody>
        {items.map((r, index) => (
          <tr key={r.timestamp + '-' + index}>
            <td>{dateTime(r.timestamp)}</td>
            <td>{r.version}</td>
            <td>
              {r.status.deviceTotal} / {r.status.connectionTotal} /{' '}
              {r.status.propertyTotal}
            </td>
            <td>
              {r.status.connectionIssues.map((i) => (
                <div key={i.communicationId}>
                  {i.communicationId} · {stateName[i.status] ?? i.status}
                </div>
              ))}
              {!r.status.connectionIssues.length && '无'}
            </td>
            <td>
              {Object.entries(r.status.storage).map(([key, value]) => (
                <div key={key}>
                  {storageNames[key] ?? key} · {stateName[value] ?? value}
                </div>
              ))}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
export function EventRows({ items }: { items: EventRecord[] }) {
  const labels: Record<string, string> = {
    'gateway.status': '网关状态',
    'app.operation': '用户操作',
    'app.error': '运行报错',
  }
  return (
    <table>
      <thead>
        <tr>
          <th>发生时间</th>
          <th>事件类型</th>
          <th>对象</th>
          <th>事件内容</th>
          <th>接收时间</th>
        </tr>
      </thead>
      <tbody>
        {items.map((e) => (
          <tr key={e.eventId}>
            <td>{dateTime(e.occurredAt)}</td>
            <td>{labels[e.type] ?? e.type}</td>
            <td>
              {[e.gatewayId, e.deviceId, e.propertyId]
                .filter(Boolean)
                .join(' / ') || '—'}
            </td>
            <td>
              <details>
                <summary>查看详情</summary>
                <pre>{JSON.stringify(e.details, null, 2)}</pre>
              </details>
            </td>
            <td>{dateTime(e.receivedAt)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
