import { dateTime, stateName } from '@/monitoring/api'
import type { EventRecord, HistoryRecord, StatusRecord } from '@/monitoring/api'
import { TrendChart } from '@/monitoring/chart'

const storageNames: Record<string, string> = {
  configDatabase: '配置库',
  collectionDatabase: '业务库',
}
export function HistoryTrends({ items }: { items: HistoryRecord[] }) {
  const groups = new Map<string, HistoryRecord[]>()
  for (const item of items) {
    const id = item.sample.propertyId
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
          <TrendChart samples={rows.map((r) => r.sample)} />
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
          <th>入库时间</th>
        </tr>
      </thead>
      <tbody>
        {items.map(({ recordId, sample: s, storedAt }) => (
          <tr key={recordId}>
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
            <td>{dateTime(storedAt)}</td>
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
          <th>异常内容</th>
          <th>上报结果</th>
          <th>完成时间</th>
        </tr>
      </thead>
      <tbody>
        {items.map((r) => (
          <tr key={r.eventId}>
            <td>{dateTime(r.occurredAt)}</td>
            <td>{r.version}</td>
            <td>
              {r.connectionIssues.map((i) => (
                <div key={i.communicationId} title={dateTime(i.timestamp)}>
                  {i.communicationId} · {stateName[i.status] ?? i.status}
                </div>
              ))}
              {Object.entries(r.storageIssues).map(([key, s]) => (
                <div key={key} title={dateTime(s.timestamp)}>
                  {storageNames[key] ?? key} · {stateName[s.status] ?? s.status}
                </div>
              ))}
              {!r.connectionIssues.length &&
                !Object.keys(r.storageIssues).length &&
                '正常'}
            </td>
            <td>
              <span className={'signal ' + (r.success ? 'good' : 'fault')}>
                {r.success ? '已确认' : '未确认'}
              </span>
              {r.failureReason && (
                <small className="cell-help">{r.failureReason}</small>
              )}
            </td>
            <td>{dateTime(r.completedAt)}</td>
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
          <th>入库时间</th>
        </tr>
      </thead>
      <tbody>
        {items.map((e) => (
          <tr key={e.eventId}>
            <td>{dateTime(e.occurredAt)}</td>
            <td>{labels[e.type] ?? e.type}</td>
            <td>
              {[e.deviceId, e.propertyId].filter(Boolean).join(' / ') || '—'}
            </td>
            <td>
              <details>
                <summary>查看详情</summary>
                <pre>{JSON.stringify(e.details, null, 2)}</pre>
              </details>
            </td>
            <td>{dateTime(e.storedAt)}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}
