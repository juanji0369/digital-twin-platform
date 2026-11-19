import { useCallback, useMemo, useSyncExternalStore } from 'react'
import { stateName } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { Icon } from '@/monitoring/icons'
import { transport } from '@/monitoring/live'

const number = new Intl.NumberFormat('zh-CN')

export function FleetOverview({
  gateways,
  visible,
}: {
  gateways: GatewayInfo[]
  visible: GatewayInfo[]
}) {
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
  const connections = useSyncExternalStore(subscribe, () =>
    views
      .map(
        (view, index) =>
          view.meta.status?.connection ?? gateways[index].status.connection,
      )
      .join(','),
  ).split(',')
  const states = new Map(
    gateways.map((item, index) => [item.gatewayId, connections[index]]),
  )
  const online = connections.filter((state) => state === 'online').length
  const offline = connections.filter((state) => state === 'offline').length
  const summary = [
    { state: 'online', count: online },
    { state: 'offline', count: offline },
    { state: 'unknown', count: gateways.length - online - offline },
  ] as const

  const shortcuts = visible.slice(0, 8)
  const middle = Math.ceil(shortcuts.length / 2)
  const group = (items: GatewayInfo[], side: string) => (
    <ul className={`fleet-rail ${side}`}>
      {items.map((item) => {
        const state = states.get(item.gatewayId) ?? item.status.connection
        return (
          <li key={item.instanceId}>
            <a href={`#gateway-${item.gatewayId}`} className="fleet-link">
              <span className="fleet-icon">
                <Icon name="cpu" size={19} />
              </span>
              <span className="fleet-name">
                <strong>{item.name}</strong>
                <small>{item.gatewayId}</small>
              </span>
              <span className="fleet-state" data-state={state}>
                {stateName[state]}
              </span>
            </a>
          </li>
        )
      })}
    </ul>
  )

  return (
    <section className="fleet-overview" aria-label="网关总体情况">
      <div className="fleet-stage">
        <div className="fleet-platform" aria-hidden="true">
          <i />
          <i />
          <i />
        </div>
        <dl className="fleet-metrics">
          <div className="fleet-total">
            <dt>全部网关</dt>
            <dd>{number.format(gateways.length)}</dd>
          </div>
          {summary.map(({ state, count }) => (
            <div key={state} className="fleet-metric" data-state={state}>
              <dt>{stateName[state]}</dt>
              <dd>{number.format(count)}</dd>
            </div>
          ))}
        </dl>
      </div>
      {group(shortcuts.slice(0, middle), 'fleet-left')}
      {group(shortcuts.slice(middle), 'fleet-right')}
      {visible.length > shortcuts.length && (
        <a className="fleet-more" href="#live-gateways">
          查看全部 {visible.length} 个匹配网关
        </a>
      )}
    </section>
  )
}
