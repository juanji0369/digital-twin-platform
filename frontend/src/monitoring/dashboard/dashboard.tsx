import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Link } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { api, messageFor, stateName } from '../api'
import type { Sample } from '../api'
import { TrendChart } from '../chart'
import { CurveSeries, pointKey, savedGroups } from './feed'
import type { GatewayRow, Group } from './feed'
import './dashboard.css'

function Curve({ series, title }: { series: CurveSeries; title: string }) {
  const samples = useSyncExternalStore(series.subscribe, series.read)
  return (
    <article className="surface p-4">
      <h3>{title}</h3>
      {samples.length ? (
        <TrendChart compact samples={samples} />
      ) : (
        <p>等待数据</p>
      )}
    </article>
  )
}
function Editor({
  rows,
  groups,
  save,
  cancel,
}: {
  rows: GatewayRow[]
  groups: Group[]
  save: (v: Group[]) => void
  cancel: () => void
}) {
  const [selected, setSelected] = useState(groups)
  const [gateway, setGateway] = useState(rows[0]?.gatewayId ?? '')
  const { data, error } = useQuery({
    queryKey: ['properties', gateway],
    enabled: !!gateway,
    queryFn: ({ signal }) =>
      api<{
        devices: {
          deviceId: string
          name: string
          properties: { propertyId: string; name: string }[]
        }[]
      }>('/dashboard/gateways/' + encodeURIComponent(gateway) + '/properties', {
        signal,
      }),
  })
  function toggle(device: string, p: string, checked: boolean) {
    setSelected((old) => {
      const others = old.filter((g) => g.gatewayId !== gateway)
      const devices = old.find((g) => g.gatewayId === gateway)?.devices ?? []
      const remaining = devices.filter((d) => d.deviceId !== device)
      const properties = (
        devices.find((d) => d.deviceId === device)?.properties ?? []
      ).filter((id) => id !== p)
      if (checked) properties.push(p)
      if (properties.length) remaining.push({ deviceId: device, properties })
      if (remaining.length)
        others.push({ gatewayId: gateway, devices: remaining })
      return others
    })
  }
  return (
    <section
      role="dialog"
      aria-label="配置曲线"
      className="surface space-y-4 p-4"
    >
      <h2>配置曲线</h2>
      <label>
        网关
        <select value={gateway} onChange={(e) => setGateway(e.target.value)}>
          {rows.map((g) => (
            <option key={g.gatewayId} value={g.gatewayId}>
              {g.name}
            </option>
          ))}
        </select>
      </label>
      {error && <p role="alert">{messageFor(error)}</p>}
      {data?.devices.map((d) => (
        <fieldset key={d.deviceId}>
          <legend>{d.name}</legend>
          {d.properties.map((p) => (
            <label key={p.propertyId}>
              <input
                type="checkbox"
                checked={
                  selected
                    .find((g) => g.gatewayId === gateway)
                    ?.devices.find((item) => item.deviceId === d.deviceId)
                    ?.properties.includes(p.propertyId) ?? false
                }
                onChange={(e) =>
                  toggle(d.deviceId, p.propertyId, e.target.checked)
                }
              />
              {p.name}
            </label>
          ))}
        </fieldset>
      ))}
      <div className="flex gap-2">
        <button onClick={() => save(selected)}>保存</button>
        <button onClick={cancel}>取消</button>
      </div>
    </section>
  )
}

export function Dashboard() {
  const [rows, setRows] = useState<GatewayRow[]>([])
  const [connection, setConnection] = useState('连接中')
  const [keyword, setKeyword] = useState('')
  const [groups, setGroups] = useState(savedGroups)
  const [editing, setEditing] = useState(false)
  const [series] = useState(() => new Map<string, CurveSeries>())
  const socket = useRef<WebSocket | null>(null)
  const current = useRef(groups)
  function update(next: Group[]) {
    const keys = new Set(
      next.flatMap((g) =>
        g.devices.flatMap((d) =>
          d.properties.map((p) => pointKey(g.gatewayId, d.deviceId, p)),
        ),
      ),
    )
    for (const key of series.keys()) if (!keys.has(key)) series.delete(key)
    for (const key of keys)
      if (!series.has(key)) series.set(key, new CurveSeries())
    current.current = next
    setGroups(next)
    localStorage.setItem('dashboard.subscriptions', JSON.stringify(next))
    if (socket.current?.readyState === WebSocket.OPEN)
      socket.current.send(
        JSON.stringify({ type: 'setSampleSubscriptions', data: next }),
      )
  }
  useEffect(() => {
    let active = true,
      timer: ReturnType<typeof setTimeout>
    function connect() {
      const ws = new WebSocket(
        new URL('/api/ws', location.href.replace(/^http/, 'ws')),
      )
      socket.current = ws
      ws.onopen = () => {
        if (!active) return
        setRows([])
        setConnection('已连接')
        ws.send(
          JSON.stringify({
            type: 'setSampleSubscriptions',
            data: current.current,
          }),
        )
      }
      ws.onmessage = (e) => {
        if (!active) return
        const m = JSON.parse(e.data)
        if (m.type === 'snapshot')
          setRows((old) =>
            [
              ...old.filter((g) => g.gatewayId !== m.gatewayId),
              { gatewayId: m.gatewayId, ...m.data },
            ].sort((a, b) => a.gatewayId.localeCompare(b.gatewayId)),
          )
        if (m.type === 'gatewayDeleted') {
          setRows((old) => old.filter((g) => g.gatewayId !== m.gatewayId))
          update(current.current.filter((g) => g.gatewayId !== m.gatewayId))
        }
        if (m.type === 'samplesReported')
          for (const sample of m.data.samples as Sample[]) {
            series
              .get(pointKey(m.gatewayId, sample.deviceId, sample.propertyId))
              ?.append({ ...sample, timestamp: m.data.timestamp })
          }
      }
      ws.onclose = () => {
        if (active) {
          setConnection('已断开，正在重连')
          timer = setTimeout(connect, 1000)
        }
      }
    }
    for (const g of current.current)
      for (const d of g.devices)
        for (const p of d.properties)
          series.set(pointKey(g.gatewayId, d.deviceId, p), new CurveSeries())
    connect()
    return () => {
      active = false
      clearTimeout(timer)
      socket.current?.close()
      series.clear()
    }
  }, [series])
  const count = (state: string) =>
    rows.filter((g) => g.status.connection === state).length
  const term = keyword.toLowerCase().trim()
  return (
    <div className="monitor-wall min-h-dvh">
      <main className="mx-auto max-w-[1600px] space-y-5 p-6">
        <header className="wall-heading">
          <h1>监控大屏</h1>
        </header>
        <div className="flex flex-wrap justify-between gap-3">
          <span>实时连接 · {connection}</span>
          <Link to="/management/gateways">网关管理</Link>
        </div>
        <dl className="grid grid-cols-4 gap-4">
          {[
            ['全部网关', rows.length],
            ['在线', count('online')],
            ['离线', count('offline')],
            ['未知', count('unknown')],
          ].map(([name, n]) => (
            <div className="surface p-4" key={name}>
              <dt>{name}</dt>
              <dd className="text-3xl">{n}</dd>
            </div>
          ))}
        </dl>
        <label>
          筛选网关
          <input
            type="search"
            placeholder="名称、ID 或连接状态"
            value={keyword}
            onChange={(e) => setKeyword(e.target.value)}
          />
        </label>
        <section className="grid gap-4 md:grid-cols-2">
          {rows
            .filter((g) =>
              [
                g.name,
                g.gatewayId,
                g.status.connection,
                stateName[g.status.connection],
              ]
                .join(' ')
                .toLowerCase()
                .includes(term),
            )
            .map((g) => (
              <article className="surface space-y-2 p-4" key={g.gatewayId}>
                <h2>
                  {g.name} · {stateName[g.status.connection]}
                </h2>
                <small>{g.gatewayId}</small>
                <p>
                  设备 {g.status.device_total} · 连接{' '}
                  {g.status.connection_total} · 功能 {g.status.property_total}
                </p>
                <p>
                  未知连接 {g.status.connection_unknown} · 异常连接{' '}
                  {g.status.connection_issues} · 未知功能{' '}
                  {g.status.property_unknown} · 异常功能{' '}
                  {g.status.property_issues}
                </p>
                <p>
                  配置 {g.status.config_database} · 历史{' '}
                  {g.status.collection_database} · 日志 {g.status.log_file}
                </p>
              </article>
            ))}
        </section>
        <section className="space-y-3">
          <header className="flex justify-between">
            <h2>实时曲线</h2>
            <button onClick={() => setEditing(true)}>配置曲线</button>
          </header>
          {editing && (
            <Editor
              rows={rows}
              groups={groups}
              cancel={() => setEditing(false)}
              save={(v) => {
                update(v)
                setEditing(false)
              }}
            />
          )}
          <div className="grid gap-4 md:grid-cols-2">
            {groups.flatMap((g) =>
              g.devices.flatMap((d) =>
                d.properties.map((p) => {
                  const key = pointKey(g.gatewayId, d.deviceId, p)
                  const source = series.get(key)
                  return (
                    source && (
                      <Curve
                        key={key}
                        series={source}
                        title={[g.gatewayId, d.deviceId, p].join(' / ')}
                      />
                    )
                  )
                }),
              ),
            )}
          </div>
        </section>
      </main>
    </div>
  )
}
