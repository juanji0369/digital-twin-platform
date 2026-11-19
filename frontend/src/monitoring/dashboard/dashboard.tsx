import { useCallback, useMemo, useState, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Navigation } from '@/shared/navigation'
import { useSession } from '@/shared/session'
import type { GatewayInfo } from '@/monitoring/api'
import { api } from '@/monitoring/api'
import { transport } from '@/monitoring/live'
import { GatewayPanel } from './gateway-panel'

function useFleetCounts(gateways: GatewayInfo[]) {
  const views = useMemo(
    () =>
      gateways.map((item) => transport.view(item.gatewayId, item.instanceId)),
    [gateways],
  )
  const subscribe = useCallback(
    (notify: () => void) => {
      views.forEach((view) => view.listeners.add(notify))
      return () => views.forEach((view) => view.listeners.delete(notify))
    },
    [views],
  )
  return useSyncExternalStore(subscribe, () => {
    let online = 0
    let offline = 0
    for (const [i, view] of views.entries()) {
      const state =
        view.meta.status?.connection ?? gateways[i].status.connection
      if (state === 'online') online++
      if (state === 'offline') offline++
    }
    return `${online}/${offline}`
  })
    .split('/')
    .map(Number)
}

export function Dashboard({
  initialGateways,
}: {
  initialGateways: GatewayInfo[]
}) {
  const { username } = useSession()
  const { data: gateways, isRefetchError } = useQuery({
    queryKey: ['dashboard', 'gateways'],
    queryFn: ({ signal }) => api<GatewayInfo[]>('/gateways', { signal }),
    initialData: initialGateways,
    staleTime: 5000,
    refetchInterval: 5000,
    refetchIntervalInBackground: true,
    gcTime: 0,
    retry: false,
  })
  const [keyword, setKeyword] = useState('')
  const [online, offline] = useFleetCounts(gateways)
  const query = keyword.trim().toLowerCase()
  const show = (item: GatewayInfo) =>
    `${item.name} ${item.gatewayId}`.toLowerCase().includes(query)
  return (
    <div className="min-h-dvh">
      <Navigation />
      <main className="mx-auto max-w-[1600px] space-y-6 p-4 sm:p-7">
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="space-y-1">
            <h1>监控大屏</h1>
            <p className="muted">网关总体状态与实时采集</p>
          </div>
          <label>
            筛选网关
            <input
              type="search"
              placeholder="名称或 ID"
              value={keyword}
              onChange={(event) => setKeyword(event.target.value)}
            />
          </label>
        </header>
        {isRefetchError && (
          <p role="status" className="notice bad">
            网关名单刷新失败，暂时显示上次结果。
          </p>
        )}
        <dl className="surface grid grid-cols-2 divide-x divide-[var(--line)] sm:grid-cols-4">
          {[
            ['全部网关', gateways.length],
            ['在线', online],
            ['离线', offline],
            ['待连接', gateways.length - online - offline],
          ].map(([label, count]) => (
            <div key={label} className="px-5 py-4">
              <dt className="muted text-sm">{label}</dt>
              <dd className="mono mt-2 text-3xl">{count}</dd>
            </div>
          ))}
        </dl>
        <section
          aria-label="网关实时状态"
          className="grid items-start gap-4 xl:grid-cols-2"
        >
          {gateways.map((item) => (
            <GatewayPanel
              key={item.instanceId}
              item={item}
              shown={show(item)}
              username={username}
            />
          ))}
          {!gateways.some(show) && (
            <p className="surface muted p-5">
              {gateways.length ? '没有符合筛选条件的网关。' : '暂无网关。'}
            </p>
          )}
        </section>
      </main>
    </div>
  )
}
