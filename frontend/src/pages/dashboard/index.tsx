import {
  Button,
  ButtonLink,
  DataTable,
  EmptyState,
  Label,
  MonoText,
  ScrollArea,
  SearchField,
  Select,
  SkipLink,
} from '@/components/ui'
import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { stateName } from '@/lib/format'
import type { GatewaySummary, Sample } from '@/types/api'
import { TrendChart } from '@/components/common/trend-chart'
import { Icon } from '@/components/common/icons'
import { StatusLabel } from '@/components/common/status-label'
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
const clockFormat = new Intl.DateTimeFormat('zh-CN', {
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
})

function LiveClock() {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [])
  return (
    <MonoText className="hidden text-xs text-(--muted) sm:inline">
      {clockFormat.format(now)}
    </MonoText>
  )
}

function FullscreenButton() {
  const [isFullscreen, setIsFullscreen] = useState(() =>
    Boolean(document.fullscreenElement),
  )
  const [error, setError] = useState('')

  useEffect(() => {
    const onFullscreen = () => {
      setIsFullscreen(Boolean(document.fullscreenElement))
      setError('')
    }
    document.addEventListener('fullscreenchange', onFullscreen)
    return () => document.removeEventListener('fullscreenchange', onFullscreen)
  }, [])

  async function toggleFullscreen() {
    const exiting = Boolean(document.fullscreenElement)
    setError('')
    try {
      if (exiting) {
        await document.exitFullscreen()
      } else {
        await document.documentElement.requestFullscreen()
      }
    } catch {
      setError(exiting ? '无法退出全屏' : '无法进入全屏')
    }
  }

  if (!document.fullscreenEnabled && !isFullscreen) return null

  return (
    <>
      <Button
        variant="ghost"
        className="min-h-8 px-2.5 py-1 text-xs"
        aria-label={isFullscreen ? '退出全屏' : '进入全屏'}
        title={isFullscreen ? '退出全屏' : '全屏大屏模式'}
        onClick={() => void toggleFullscreen()}
      >
        <Icon name={isFullscreen ? 'minimize' : 'maximize'} size={15} />
      </Button>
      {error && (
        <span role="alert" className="text-xs text-(--warning)">
          {error}
        </span>
      )}
    </>
  )
}

function Curve({
  series,
  title,
  location,
  expanded,
  onToggleExpand,
  onRemove,
}: {
  series: CurveSeries
  title: string
  location: string
  expanded: boolean
  onToggleExpand: () => void
  onRemove: () => void
}) {
  const samples = useSyncExternalStore(series.subscribe, series.read)
  const latest = samples.at(-1)
  const validValues = samples
    .map((s) => s.value)
    .filter((v): v is number => v !== undefined)
  const minVal = validValues.length ? Math.min(...validValues) : undefined
  const maxVal = validValues.length ? Math.max(...validValues) : undefined
  const avgVal = validValues.length
    ? validValues.reduce((a, b) => a + b, 0) / validValues.length
    : undefined

  return (
    <WallPanel
      as="article"
      className={`flex min-w-0 flex-col justify-between p-4 wrap-anywhere transition-colors hover:border-(--accent)/55 ${expanded ? 'col-span-full' : 'only:col-span-full'}`}
    >
      <header className="mb-2 flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h3 className="truncate text-base font-semibold text-white">
              {title}
            </h3>
            {latest?.timestamp !== undefined && (
              <MonoText className="text-[11px] text-(--muted)">
                {clockFormat.format(latest.timestamp)}
              </MonoText>
            )}
          </div>
          <p className="truncate text-xs text-(--muted)">{location}</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {latest?.value !== undefined && (
            <MonoText
              className="text-2xl leading-none font-bold text-(--accent)"
              aria-label="最新读数"
            >
              {number.format(latest.value)}
            </MonoText>
          )}
          {latest?.code && latest.value === undefined && (
            <span className="rounded-md bg-amber-300/12 px-2 py-1 text-xs font-medium text-amber-300">
              {stateName[latest.code] ?? latest.code}
            </span>
          )}
          <div className="flex items-center gap-0.5 border-s border-(--line)/70 ps-2">
            <Button
              variant="ghost"
              className="min-h-7.5 px-1.5 py-1"
              aria-label={expanded ? `还原 ${title}` : `放大 ${title}`}
              title={expanded ? '还原大小' : '全宽查看'}
              onClick={onToggleExpand}
            >
              <Icon name={expanded ? 'minimize' : 'maximize'} size={14} />
            </Button>
            <Button
              variant="ghost"
              className="min-h-7.5 px-1.5 py-1 hover:text-(--danger)"
              aria-label={`取消订阅 ${title}`}
              title="取消订阅"
              onClick={onRemove}
            >
              <Icon name="close" size={14} />
            </Button>
          </div>
        </div>
      </header>

      {samples.length ? (
        <>
          <TrendChart variant="live" samples={samples} />
          <footer className="mt-2 flex flex-wrap items-center justify-between gap-3 border-t border-(--line)/70 pt-2.5 text-xs text-(--muted)">
            <div className="flex flex-wrap items-center gap-4">
              <span>
                最小{' '}
                <MonoText className="font-semibold text-cyan-100">
                  {minVal !== undefined ? number.format(minVal) : '—'}
                </MonoText>
              </span>
              <span>
                平均{' '}
                <MonoText className="font-semibold text-cyan-100">
                  {avgVal !== undefined ? number.format(avgVal) : '—'}
                </MonoText>
              </span>
              <span>
                最大{' '}
                <MonoText className="font-semibold text-cyan-100">
                  {maxVal !== undefined ? number.format(maxVal) : '—'}
                </MonoText>
              </span>
            </div>
            <MonoText className="text-[11px]">
              有效样点 {validValues.length} / {samples.length}
            </MonoText>
          </footer>
        </>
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
  const [issuesOnly, setIssuesOnly] = useState(false)
  const [viewMode, setViewMode] = useState<'grid' | 'list'>('grid')
  const [keyword, setKeyword] = useState('')
  const [groups, setGroups] = useState(savedGroups)
  const [editing, setEditing] = useState(false)
  const [editorGateway, setEditorGateway] = useState<string>()
  const [expandedCurves, setExpandedCurves] = useState<Set<string>>(
    () => new Set(),
  )
  const [reconnectTick, setReconnectTick] = useState(0)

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

  function removeCurve(
    gatewayId: string,
    deviceId: string,
    propertyId: string,
  ) {
    const next = current.current
      .map((g) =>
        g.gatewayId !== gatewayId
          ? g
          : {
              ...g,
              devices: g.devices
                .map((d) =>
                  d.deviceId !== deviceId
                    ? d
                    : {
                        ...d,
                        properties: d.properties.filter(
                          (p) => p !== propertyId,
                        ),
                      },
                )
                .filter((d) => d.properties.length > 0),
            },
      )
      .filter((g) => g.devices.length > 0)
    update(next)
  }

  useEffect(() => {
    let active = true,
      timer: ReturnType<typeof setTimeout>
    function connect() {
      setConnection('connecting')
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
              ?.append(sample)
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
  }, [series, reconnectTick])

  const term = keyword.toLowerCase().trim()
  const shown = rows.filter((row) => {
    const state = row.status.connection
    const label = fleetStates.find((item) => item.id === state)?.label
    const hasIssue =
      state === 'offline' ||
      row.status.connection_issues > 0 ||
      row.status.property_issues > 0 ||
      (row.status.collection_database !== 'ok' &&
        row.status.collection_database !== 'unknown')
    return (
      (filter === 'all' || filter === state) &&
      (!issuesOnly || hasIssue) &&
      [row.name, row.gatewayId, state, label, stateName[state]]
        .join(' ')
        .toLowerCase()
        .includes(term)
    )
  })

  const gatewayNames = new Map(rows.map((row) => [row.gatewayId, row.name]))
  const subscriptionCountByGateway = new Map(
    groups.map((g) => [
      g.gatewayId,
      g.devices.reduce((sum, d) => sum + d.properties.length, 0),
    ]),
  )
  const curveCount = groups.reduce(
    (total, group) =>
      total +
      group.devices.reduce((sum, device) => sum + device.properties.length, 0),
    0,
  )

  function openCurveEditor(initialGateway?: string) {
    deletedDuringEdit.current = new Set()
    setEditorGateway(initialGateway)
    setEditing(true)
  }

  return (
    <div className="monitor-wall min-h-dvh bg-(--canvas) text-(--ink) scheme-dark">
      <SkipLink href="#wall-main">跳到主要内容</SkipLink>
      <header className="sticky top-0 z-30 border-b border-(--line) bg-[#051223]/92 shadow-[0_4px_20px_rgb(0_0_0/0.4)] backdrop-blur-md">
        <div className="mx-auto grid min-h-[64px] max-w-[1920px] grid-cols-1 items-center gap-3 px-6 py-2 md:grid-cols-[1fr_minmax(20rem,1fr)_1fr] md:py-0">
          <nav
            className="flex items-center gap-4 text-sm font-medium text-(--muted)"
            aria-label="大屏导航"
          >
            <a
              href="#gateway-status-heading"
              className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 transition-colors hover:bg-white/5 hover:text-(--accent)"
            >
              网关状态
              <MonoText className="rounded bg-white/8 px-1.5 py-0.5 text-[11px] text-cyan-200">
                {rows.length}
              </MonoText>
            </a>
            <a
              href="#live-curves-heading"
              className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 transition-colors hover:bg-white/5 hover:text-(--accent)"
            >
              实时曲线
              <MonoText className="rounded bg-white/8 px-1.5 py-0.5 text-[11px] text-cyan-200">
                {curveCount}
              </MonoText>
            </a>
          </nav>
          <div className="relative isolate -mt-1 grid h-[60px] place-items-center text-center before:absolute before:inset-0 before:-z-10 before:bg-linear-to-b before:from-cyan-400/75 before:to-blue-600/50 before:[clip-path:polygon(0_0,100%_0,93%_100%,7%_100%)] after:absolute after:inset-[1px] after:-z-10 after:bg-linear-to-b after:from-[#0c6874] after:via-[#082d46] after:to-[#041022] after:[clip-path:polygon(0_0,100%_0,93%_100%,7%_100%)]">
            <h1 className="text-[clamp(1.2rem,1.8vw,1.9rem)] leading-none font-bold tracking-[0.16em] text-white drop-shadow-[0_0_12px_rgb(56_232_245/0.45)]">
              工业设备监控大屏
            </h1>
          </div>
          <div className="flex flex-wrap items-center justify-end gap-2.5">
            <LiveClock />
            <span
              role="status"
              className={`inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium ${connection === 'connected' ? 'border-emerald-400/30 bg-emerald-400/10 text-emerald-200' : 'border-amber-400/30 bg-amber-400/10 text-amber-200'}`}
            >
              <i
                className={`size-2 rounded-full bg-current ${connection === 'connected' ? 'animate-pulse' : ''}`}
                aria-hidden="true"
              />
              {connectionLabels[connection]}
            </span>
            {connection === 'retrying' && (
              <Button
                variant="ghost"
                className="min-h-8 px-2.5 py-1 text-xs"
                onClick={() => setReconnectTick((t) => t + 1)}
              >
                <Icon name="refresh" size={14} />
                重连
              </Button>
            )}
            <FullscreenButton />
            <ButtonLink
              className="min-h-8 shrink-0 py-1 text-xs"
              to="/management/gateways"
            >
              网关管理
            </ButtonLink>
          </div>
        </div>
      </header>

      <main
        id="wall-main"
        className="mx-auto grid max-w-[1920px] gap-6 px-6 py-5"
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
          <header className="flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-3">
              <h2
                id="gateway-status-heading"
                className="scroll-mt-20 text-lg font-bold tracking-wide text-cyan-100"
              >
                网关状态
              </h2>
              <span className="rounded-full border border-(--line) bg-(--paper) px-2.5 py-0.5 text-xs text-(--muted)">
                显示 <MonoText className="text-white">{shown.length}</MonoText>{' '}
                / <MonoText>{rows.length}</MonoText>
              </span>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <SearchField
                className="w-64 sm:w-72"
                label="搜索网关"
                icon={<Icon name="search" size={16} />}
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
              <Button
                variant={issuesOnly ? 'primary' : 'secondary'}
                aria-pressed={issuesOnly}
                onClick={() => setIssuesOnly((v) => !v)}
              >
                <Icon name="warning" size={15} />
                仅看异常
              </Button>
              <div
                className="inline-flex rounded-lg border border-(--line) bg-(--paper) p-0.5"
                role="group"
                aria-label="网关视图切换"
              >
                <Button
                  variant={viewMode === 'grid' ? 'primary' : 'ghost'}
                  className="min-h-8 px-2.5 py-1 text-xs"
                  aria-pressed={viewMode === 'grid'}
                  onClick={() => setViewMode('grid')}
                >
                  <Icon name="grid" size={14} />
                  卡片
                </Button>
                <Button
                  variant={viewMode === 'list' ? 'primary' : 'ghost'}
                  className="min-h-8 px-2.5 py-1 text-xs"
                  aria-pressed={viewMode === 'list'}
                  onClick={() => setViewMode('list')}
                >
                  <Icon name="list" size={14} />
                  列表
                </Button>
              </div>
            </div>
          </header>

          {shown.length ? (
            viewMode === 'grid' ? (
              <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
                {shown.map((row) => (
                  <GatewayStatus
                    key={row.gatewayId}
                    row={row}
                    subscribedCount={
                      subscriptionCountByGateway.get(row.gatewayId) ?? 0
                    }
                    onConfigureCurves={openCurveEditor}
                  />
                ))}
              </div>
            ) : (
              <WallPanel>
                <ScrollArea>
                  <DataTable aria-label="网关状态列表">
                    <thead>
                      <tr>
                        <th>网关名称</th>
                        <th>网关 ID</th>
                        <th>连接状态</th>
                        <th className="text-right">设备</th>
                        <th className="text-right">连接</th>
                        <th className="text-right">异常连接</th>
                        <th className="text-right">未知连接</th>
                        <th className="text-right">功能</th>
                        <th className="text-right">异常功能</th>
                        <th className="text-right">未知功能</th>
                        <th>补传缓存</th>
                        <th className="text-right">操作</th>
                      </tr>
                    </thead>
                    <tbody>
                      {shown.map((row) => (
                        <tr key={row.gatewayId}>
                          <td className="font-medium text-white">{row.name}</td>
                          <td>
                            <MonoText className="text-xs text-(--muted)">
                              {row.gatewayId}
                            </MonoText>
                          </td>
                          <td>
                            <StatusLabel state={row.status.connection} />
                          </td>
                          <td className="text-right font-mono">
                            {row.status.device_total}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.connection_total}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.connection_issues}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.connection_unknown}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.property_total}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.property_issues}
                          </td>
                          <td className="text-right font-mono">
                            {row.status.connection_unknown}
                          </td>
                          <td>
                            <StatusLabel
                              state={row.status.collection_database}
                              compact
                            />
                          </td>
                          <td className="text-right">
                            <Button
                              variant="ghost"
                              className="min-h-7.5 px-2 py-1 text-xs text-cyan-200"
                              onClick={() => openCurveEditor(row.gatewayId)}
                            >
                              订阅曲线
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </DataTable>
                </ScrollArea>
              </WallPanel>
            )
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
                        setIssuesOnly(false)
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
          <header className="flex flex-wrap items-center justify-between gap-4">
            <div className="flex items-center gap-3">
              <h2
                id="live-curves-heading"
                className="scroll-mt-20 text-lg font-bold tracking-wide text-cyan-100"
              >
                实时曲线
              </h2>
              <span className="rounded-full border border-(--line) bg-(--paper) px-2.5 py-0.5 text-xs text-(--muted)">
                <MonoText className="text-white">{curveCount}</MonoText> 条订阅
              </span>
            </div>
            <Button variant="primary" onClick={() => openCurveEditor()}>
              <Icon name="sliders" size={16} /> 配置曲线
            </Button>
          </header>
          {curveCount ? (
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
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
                          expanded={expandedCurves.has(key)}
                          onToggleExpand={() =>
                            setExpandedCurves((old) => {
                              const next = new Set(old)
                              if (next.has(key)) next.delete(key)
                              else next.add(key)
                              return next
                            })
                          }
                          onRemove={() =>
                            removeCurve(g.gatewayId, d.deviceId, p)
                          }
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
                <Button variant="primary" onClick={() => openCurveEditor()}>
                  <Icon name="sliders" size={16} /> 立即配置曲线
                </Button>
              </EmptyState>
            </WallPanel>
          )}
        </section>
      </main>

      {editing && (
        <CurveEditor
          rows={rows}
          groups={groups}
          initialGateway={editorGateway}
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
