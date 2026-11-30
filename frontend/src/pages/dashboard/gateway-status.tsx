import { Button, ButtonLink, MonoText } from '@/components/ui'
import { Icon } from '@/components/common/icons'
import { StatusLabel } from '@/components/common/status-label'
import { WallPanel } from './wall-overview'
import type { GatewaySummary } from '@/types/api'

function RatioStrip({
  total,
  issues,
  unknown,
}: {
  total: number
  issues: number
  unknown: number
}) {
  if (!total) {
    return <div className="mt-1.5 h-1 w-full rounded-full bg-white/8" />
  }
  const ok = Math.max(0, total - issues - unknown)
  return (
    <div className="mt-1.5 flex h-1 w-full overflow-hidden rounded-full bg-white/8">
      {ok > 0 && (
        <div
          className="h-full bg-emerald-400/85"
          style={{ width: `${(ok / total) * 100}%` }}
        />
      )}
      {unknown > 0 && (
        <div
          className="h-full bg-sky-400/60"
          style={{ width: `${(unknown / total) * 100}%` }}
        />
      )}
      {issues > 0 && (
        <div
          className="h-full bg-amber-400"
          style={{ width: `${(issues / total) * 100}%` }}
        />
      )}
    </div>
  )
}

export function GatewayStatus({
  row,
  subscribedCount = 0,
  onConfigureCurves,
}: {
  row: GatewaySummary
  subscribedCount?: number
  onConfigureCurves?: (gatewayId: string) => void
}) {
  const { name, gatewayId, status } = row
  const hasIssue =
    status.connection === 'offline' ||
    status.connection_issues > 0 ||
    status.property_issues > 0 ||
    (status.collection_database !== 'ok' &&
      status.collection_database !== 'unknown')
  const borderAccent =
    status.connection === 'online'
      ? 'border-s-emerald-400'
      : status.connection === 'offline'
        ? 'border-s-amber-400'
        : 'border-s-sky-400/70'

  return (
    <WallPanel
      as="article"
      className={`group flex min-w-0 flex-col justify-between border-s-3 p-4 transition-all duration-150 hover:border-(--accent)/65 ${borderAccent} ${hasIssue ? 'shadow-[inset_0_0_24px_rgb(251_191_36/0.06)]' : ''}`}
    >
      <div>
        <header className="flex items-center gap-3">
          <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-(--accent)/25 bg-(--accent-soft) text-(--accent)">
            <Icon name="cpu" size={20} />
          </span>
          <div className="min-w-0 flex-1 wrap-anywhere">
            <h3 className="truncate text-base font-semibold tracking-tight text-white">
              {name}
            </h3>
            <MonoText
              as="p"
              className="mt-0.5 truncate text-xs text-(--muted)"
              translate="no"
            >
              {gatewayId}
            </MonoText>
          </div>
          <StatusLabel state={status.connection} />
        </header>

        <dl className="my-3.5 grid grid-cols-3 gap-3 border-t border-(--line)/70 pt-3 [&_dt]:text-xs [&_dt]:font-medium [&_dt]:text-(--muted)">
          <div>
            <dt>设备</dt>
            <MonoText
              as="dd"
              className="mt-1 text-2xl font-semibold text-white wrap-anywhere"
            >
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
            <div key={label} className="border-s border-(--line)/60 ps-3">
              <dt>{label}</dt>
              <MonoText
                as="dd"
                className="mt-1 text-2xl font-semibold text-white wrap-anywhere"
              >
                {total}
              </MonoText>
              <RatioStrip
                total={Number(total)}
                issues={Number(issues)}
                unknown={Number(unknown)}
              />
              <dd className="mt-1 flex flex-wrap gap-x-2 gap-y-0.5 text-[11px] text-(--muted) tabular-nums">
                <span>未知 {unknown}</span>
                <span className={issues ? 'font-medium text-(--warning)' : undefined}>
                  异常 {issues}
                </span>
              </dd>
            </div>
          ))}
        </dl>
      </div>

      <footer className="flex flex-wrap items-center justify-between gap-2 border-t border-(--line)/70 pt-3">
        <dl className="flex items-center gap-2">
          <dt className="text-xs font-medium text-(--muted)">补传缓存</dt>
          <dd>
            <StatusLabel state={status.collection_database} compact />
          </dd>
        </dl>
        <div className="flex items-center gap-1">
          {onConfigureCurves && (
            <Button
              variant="ghost"
              className="min-h-7.5 px-2 py-1 text-xs text-cyan-200 hover:bg-(--accent-soft) hover:text-(--accent)"
              onClick={() => onConfigureCurves(gatewayId)}
            >
              <Icon name="sliders" size={13} />
              曲线{subscribedCount > 0 ? ` (${subscribedCount})` : ''}
            </Button>
          )}
          <ButtonLink
            variant="ghost"
            className="min-h-7.5 px-2 py-1 text-xs"
            to="/management/gateways/$gatewayId/config"
            params={{ gatewayId }}
          >
            配置
          </ButtonLink>
        </div>
      </footer>
    </WallPanel>
  )
}
