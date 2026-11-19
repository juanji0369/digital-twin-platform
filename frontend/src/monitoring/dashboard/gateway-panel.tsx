import { useMemo } from 'react'
import { dateTime, stateName } from '@/monitoring/api'
import type { Configuration, GatewayInfo } from '@/monitoring/api'
import { transport, useGateway } from '@/monitoring/live'
import { PointList } from './point-list'

function bindings(config?: Configuration) {
  return (
    config?.devices.flatMap((device) => {
      const id = device.id
      if (!id) return []
      return device.communication.flatMap(({ protocol, properties }) =>
        properties.map((point) => ({
          device: id,
          deviceName: device.remark || id,
          point,
          protocol,
        })),
      )
    }) ?? []
  )
}

export function GatewayPanel({
  item,
  username,
  shown,
}: {
  item: GatewayInfo
  username: string
  shown: boolean
}) {
  const { gatewayId, name } = item
  const view = transport.view(gatewayId, item.instanceId)
  const live = useGateway(view)
  const status = live.status ?? item.status
  const runtime = status.runtime?.status
  const points = useMemo(() => bindings(live.config?.config), [live.config])
  const problems = runtime
    ? runtime.connectionIssues.filter((issue) => issue.status !== 'UNKNOWN')
        .length +
      Object.values(runtime.storage).filter(
        (state) => !['OK', 'UNKNOWN'].includes(state.status),
      ).length
    : 0
  return (
    <article
      id={`gateway-${gatewayId}`}
      tabIndex={-1}
      hidden={!shown}
      className="surface min-w-0 overflow-hidden"
    >
      <header className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] px-4 py-4">
        <div>
          <h2>{name}</h2>
          <p className="mono muted text-xs">{gatewayId}</p>
        </div>
        <span
          className={
            status.connection === 'online'
              ? 'text-sm font-medium text-emerald-300'
              : 'muted text-sm'
          }
        >
          {stateName[status.connection]}
        </span>
      </header>
      <div className="flex flex-wrap gap-x-4 gap-y-1 border-b border-[var(--line)] px-4 py-3 text-sm">
        <span>设备 {status.deviceTotal}</span>
        <span>发布版本 {status.version}</span>
        {status.runtime && <span>运行版本 {status.runtime.version}</span>}
        {runtime && (
          <span className={problems ? 'font-medium text-orange-300' : 'muted'}>
            异常 {problems}
          </span>
        )}
        <span className="muted">
          {live.link === 'connected'
            ? dateTime(status.runtime?.timestamp ?? 0)
            : '实时通道重连中'}
        </span>
      </div>
      {runtime && (problems > 0 || runtime.connectionIssues.length > 0) && (
        <details className="border-b border-[var(--line)] px-4 py-3 text-sm">
          <summary className="cursor-pointer">查看连接与存储问题</summary>
          <ul className="mt-2 space-y-1 muted">
            {runtime.connectionIssues.map((issue) => (
              <li key={`${issue.deviceId}/${issue.communicationId}`}>
                {issue.deviceId} / {issue.communicationId} ·{' '}
                {stateName[issue.status] ?? issue.status}
              </li>
            ))}
            {Object.entries(runtime.storage)
              .filter(([, state]) => !['OK', 'UNKNOWN'].includes(state.status))
              .map(([key, state]) => (
                <li key={key}>
                  {key === 'configDatabase' ? '配置库' : '业务库'} ·{' '}
                  {stateName[state.status] ?? state.status}
                </li>
              ))}
          </ul>
        </details>
      )}
      {live.error && (
        <p role="alert" className="notice bad m-3">
          {live.error}
        </p>
      )}
      <PointList
        view={view}
        username={username}
        points={points}
        loaded={live.config !== null}
      />
    </article>
  )
}
