import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Navigation } from '@/shared/navigation'
import { useSession } from '@/shared/session'
import type { GatewayInfo } from '@/monitoring/api'
import { api } from '@/monitoring/api'
import { FleetOverview } from './fleet-overview'
import './dashboard.css'
import { GatewayPanel } from './gateway-panel'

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
  const query = keyword.trim().toLowerCase()
  const show = (item: GatewayInfo) =>
    `${item.name} ${item.gatewayId}`.toLowerCase().includes(query)
  const visible = gateways.filter(show)
  return (
    <div className="monitor-wall min-h-dvh">
      <Navigation />
      <main className="mx-auto max-w-[1600px] space-y-6 p-4 sm:p-7">
        <header className="wall-heading">
          <h1>监控大屏</h1>
        </header>
        {isRefetchError && (
          <p role="status" className="notice bad">
            网关名单刷新失败，暂时显示上次结果。
          </p>
        )}
        <FleetOverview gateways={gateways} visible={visible} />
        <div id="live-gateways" className="wall-list-heading">
          <h2>实时采集</h2>
          <label>
            筛选网关
            <input
              type="search"
              placeholder="名称或 ID"
              value={keyword}
              onChange={(event) => setKeyword(event.target.value)}
            />
          </label>
        </div>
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
          {!visible.length && (
            <p className="surface muted p-5">
              {gateways.length ? '没有符合筛选条件的网关。' : '暂无网关。'}
            </p>
          )}
        </section>
      </main>
    </div>
  )
}
