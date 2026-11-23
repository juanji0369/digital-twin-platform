import { MonoText } from '@/components/ui'
import { Icon } from '@/components/common/icons'
import { StatusLabel } from '@/components/common/status-label'
import { WallPanel } from './wall-overview'
import type { GatewaySummary } from '@/types/api'

export function GatewayStatus({ row }: { row: GatewaySummary }) {
  const { name, gatewayId, status } = row

  return (
    <WallPanel as="article" className="min-w-0 p-4">
      <header className="flex items-center gap-3">
        <span className="grid size-11 shrink-0 place-items-center rounded-lg bg-(--accent-soft) text-(--accent)">
          <Icon name="cpu" size={27} />
        </span>
        <div className="min-w-0 flex-1 wrap-anywhere">
          <h3 className="text-lg font-semibold">{name}</h3>
          <MonoText
            as="p"
            className="text-(--muted) mt-0.5 text-xs"
            translate="no"
          >
            {gatewayId}
          </MonoText>
        </div>
        <StatusLabel state={status.connection} />
      </header>
      <dl className="my-3.5 grid grid-cols-3 divide-x divide-(--line) border-t border-(--line) pt-3 [&>div+div]:pl-2.5 [&_dt]:text-sm [&_dt]:text-(--muted)">
        <div>
          <dt>设备</dt>
          <MonoText as="dd" className="text-2xl font-semibold wrap-anywhere">
            {status.device_total}
          </MonoText>
        </div>
        {[
          [
            '连接',
            status.connection_total,
            status.connection_unknown,
            status.connection_issues,
          ],
          [
            '功能',
            status.property_total,
            status.property_unknown,
            status.property_issues,
          ],
        ].map(([label, total, unknown, issues]) => (
          <div key={label}>
            <dt>{label}</dt>
            <MonoText as="dd" className="text-2xl font-semibold wrap-anywhere">
              {total}
            </MonoText>
            <dd className="text-(--muted) mt-1 flex flex-wrap gap-x-2 gap-y-0.5 text-xs tabular-nums">
              <span>未知 {unknown}</span>
              <span className={issues ? 'text-(--warning)' : undefined}>
                异常 {issues}
              </span>
            </dd>
          </div>
        ))}
      </dl>
      <dl className="grid grid-cols-3 gap-2 border-t border-(--line) pt-3">
        {[
          ['配置', status.config_database],
          ['历史', status.collection_database],
          ['日志', status.log_file],
        ].map(([label, state]) => (
          <div
            key={label}
            className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1"
          >
            <dt className="text-(--muted) text-xs">{label}</dt>
            <dd className="min-w-0">
              <StatusLabel state={state} compact />
            </dd>
          </div>
        ))}
      </dl>
    </WallPanel>
  )
}
