import {
  Button,
  ButtonLink,
  EmptyState,
  Label,
  MonoText,
  SearchField,
  Select,
  SkipLink,
} from '@/components/ui'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { stateName } from '@/lib/format'
import type { GatewaySummary, Sample } from '@/types/api'
import { TrendChart } from '@/components/common/trend-chart'
import { Icon } from '@/components/common/icons'
import { GatewayStatus } from './gateway-status'
import { CurveEditor } from './curve-editor'
import { CurveSeries, pointKey, savedGroups } from './feed'
import type { CurveSubscription } from './feed'

import { fleetStates, WallOverview, WallPanel } from './wall-overview'

const connectionLabels = {
  connecting: '正在连接…',
  connected: '实时连接正常',
  retrying: '连接已断开，正在重连…',
}

const number = new Intl.NumberFormat('zh-CN', { maximumSignificantDigits: 10 })

function Curve({
  series,
  title,
  location,
}: {
  series: CurveSeries
  title: string
  location: string
}) {
  const samples = useSyncExternalStore(series.subscribe, series.read)
  const latest = samples.at(-1)
  return (
    <WallPanel
      as="article"
      className="min-w-0 p-5 wrap-anywhere only:col-span-full"
    >
      <header className="mb-2 flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="text-lg font-semibold">{title}</h3>
          <p className="text-(--muted) text-sm">{location}</p>
        </div>
        {latest?.value !== undefined && (
          <MonoText
            className="text-2xl font-semibold text-(--accent)"
            aria-label="最新读数"
          >
            {number.format(latest.value)}
          </MonoText>
        )}
        {latest?.code && latest.value === undefined && (
          <span className="rounded bg-amber-300/10 px-2 py-1 text-xs text-amber-300">
            {stateName[latest.code] ?? latest.code}
          </span>
        )}
      </header>
      {samples.length ? (
        <TrendChart variant="live" samples={samples} />
      ) : (
        <EmptyState as="p">等待数据</EmptyState>
      )}
    </WallPanel>
  )
}

export function DashboardPage() {
  const [rows, setRows] = useState<GatewaySummary[]>([])
  const [connection, setConnection] =
    useState<keyof typeof connectionLabels>('connecting')
  const [filter, setFilter] = useState('all')
  const [keyword, setKeyword] = useState('')
  const [groups, setGroups] = useState(savedGroups)
  const [editing, setEditing] = useState(false)
  const [series] = useState(
    () =>
      new Map(
        groups.flatMap((g) =>
          g.devices.flatMap((d) =>
            d.properties.map(
              (p) =>
                [
                  pointKey(g.gatewayId, d.deviceId, p),
                  new CurveSeries(),
                ] as const,
            ),
          ),
        ),
      ),
  )
  const socket = useRef<WebSocket | null>(null)
  const current = useRef(groups)
  const deletedDuringEdit = useRef<Set<string> | null>(null)
  function update(next: CurveSubscription[]) {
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
        setConnection('connected')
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
          deletedDuringEdit.current?.add(m.gatewayId)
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
          setConnection('retrying')
          timer = setTimeout(connect, 1000)
        }
      }
    }
    connect()
    return () => {
      active = false
      clearTimeout(timer)
      socket.current?.close()
    }
  }, [series])
  const term = keyword.toLowerCase().trim()
  const shown = rows.filter((row) => {
    const state = row.status.connection
    const label = fleetStates.find((item) => item.id === state)?.label
    return (
      (filter === 'all' || filter === state) &&
      [row.name, row.gatewayId, state, label, stateName[state]]
        .join(' ')
        .toLowerCase()
        .includes(term)
    )
  })
  const gatewayNames = new Map(rows.map((row) => [row.gatewayId, row.name]))
  const curveCount = groups.reduce(
    (total, group) =>
      total +
      group.devices.reduce((sum, device) => sum + device.properties.length, 0),
    0,
  )

  return (
    <div className="monitor-wall min-h-dvh bg-(--canvas) text-(--ink) scheme-dark">
      <SkipLink href="#wall-main">跳到主要内容</SkipLink>
      <header className="relative border-b border-cyan-500/45 bg-linear-to-b from-[#0a304c] to-[#030d25] shadow-[0_3px_16px_#00c9ff22]">
        <div className="mx-auto grid h-[68px] max-w-[1920px] grid-cols-[1fr_minmax(21rem,1.1fr)_1fr] items-center gap-3 px-6">
          <nav
            className="flex items-center gap-4 text-sm text-cyan-100"
            aria-label="大屏导航"
          >
            <a href="#gateway-status-heading" className="hover:text-cyan-300">
              网关状态
            </a>
            <a href="#live-curves-heading" className="hover:text-cyan-300">
              实时曲线
            </a>
          </nav>
          <div className="relative isolate -mt-1 grid h-[68px] place-items-center text-center before:absolute before:inset-0 before:-z-10 before:bg-linear-to-b before:from-cyan-400/75 before:to-blue-600/55 before:[clip-path:polygon(0_0,100%_0,93%_100%,7%_100%)] after:absolute after:inset-[1px] after:-z-10 after:bg-linear-to-b after:from-[#097d86] after:via-[#073552] after:to-[#030d28] after:[clip-path:polygon(0_0,100%_0,93%_100%,7%_100%)]">
            <h1 className="text-[clamp(1.35rem,1.95vw,2.15rem)] leading-none font-bold tracking-[.15em] text-white drop-shadow-[0_0_10px_#6dfaff88]">
              工业设备监控大屏
            </h1>
          </div>
          <div className="flex items-center justify-end gap-3">
            <span
              role="status"
              className={`flex items-center gap-1.5 text-xs ${connection === 'connected' ? 'text-emerald-200' : 'text-amber-200'}`}
            >
              <i
                className="size-2 rounded-full bg-current"
                aria-hidden="true"
              />
              {connectionLabels[connection]}
            </span>
            <ButtonLink className="shrink-0" to="/management/gateways">
              网关管理
            </ButtonLink>
          </div>
        </div>
      </header>
      <main
        id="wall-main"
        className="mx-auto grid max-w-[1920px] gap-6 px-6 py-6"
        tabIndex={-1}
      >
        <WallOverview
          rows={rows}
          filter={filter}
          select={(state) => {
            setFilter(state)
            document
              .getElementById('gateway-status-heading')
              ?.scrollIntoView({ block: 'nearest' })
          }}
        />
        <section
          className="grid min-w-0 gap-4"
          aria-labelledby="gateway-status-heading"
        >
          <header className="flex items-center justify-between gap-4">
            <h2
              id="gateway-status-heading"
              className="scroll-mt-4 text-xl font-bold tracking-wide text-cyan-100"
            >
              网关状态
            </h2>
            <div className="flex gap-2.5">
              <SearchField
                className="w-80"
                label="搜索网关"
                icon={<Icon name="search" size={17} />}
                name="gateway-search"
                autoComplete="off"
                placeholder="搜索网关名称、ID 或状态…"
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
              />
              <Label>
                <span className="sr-only">连接状态</span>
                <Select
                  name="gateway-status"
                  value={filter}
                  onChange={(e) => setFilter(e.target.value)}
                >
                  <option value="all">全部状态</option>
                  {fleetStates.map(({ id, label }) => (
                    <option key={id} value={id}>
                      {label}
                    </option>
                  ))}
                </Select>
              </Label>
            </div>
          </header>
          {shown.length ? (
            <div className="grid grid-cols-3 gap-4">
              {shown.map((row) => (
                <GatewayStatus key={row.gatewayId} row={row} />
              ))}
            </div>
          ) : (
            <WallPanel>
              <EmptyState>
                <Icon name="cpu" size={26} />
                {rows.length ? (
                  <>
                    <p>没有符合筛选条件的网关。</p>
                    <Button
                      onClick={() => {
                        setKeyword('')
                        setFilter('all')
                      }}
                    >
                      清除筛选
                    </Button>
                  </>
                ) : connection === 'connected' ? (
                  <>
                    <p>暂无网关。登记后即可在这里查看状态。</p>
                    <ButtonLink to="/management/gateways">
                      前往网关管理
                    </ButtonLink>
                  </>
                ) : (
                  <p role="status">等待实时连接获取网关状态…</p>
                )}
              </EmptyState>
            </WallPanel>
          )}
        </section>
        <section
          className="grid min-w-0 gap-4"
          aria-labelledby="live-curves-heading"
        >
          <header className="flex items-center justify-between gap-4">
            <h2
              id="live-curves-heading"
              className="scroll-mt-4 text-xl font-bold tracking-wide text-cyan-100"
            >
              实时曲线
            </h2>
            <div className="flex items-center gap-4">
              <span className="text-sm text-(--muted)">
                {curveCount} 条订阅
              </span>
              <Button
                variant="primary"
                onClick={() => {
                  deletedDuringEdit.current = new Set()
                  setEditing(true)
                }}
              >
                <Icon name="sliders" size={17} /> 配置曲线
              </Button>
            </div>
          </header>
          {curveCount ? (
            <div className="grid grid-cols-2 gap-4">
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
                          title={p}
                          location={[
                            gatewayNames.get(g.gatewayId) ?? g.gatewayId,
                            d.deviceId,
                          ].join(' / ')}
                        />
                      )
                    )
                  }),
                ),
              )}
            </div>
          ) : (
            <WallPanel>
              <EmptyState>
                <Icon name="activity" size={32} />
                <h3 className="font-medium wrap-anywhere">暂无实时曲线</h3>
                <p>通过「配置曲线」选择要监控的功能。</p>
              </EmptyState>
            </WallPanel>
          )}
        </section>
      </main>
      {editing && (
        <CurveEditor
          rows={rows}
          groups={groups}
          cancel={() => {
            deletedDuringEdit.current = null
            setEditing(false)
          }}
          save={(next) => {
            update(
              next.filter(
                (group) => !deletedDuringEdit.current?.has(group.gatewayId),
              ),
            )
          }}
        />
      )}
    </div>
  )
}
