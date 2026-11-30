import { MonoText } from '@/components/ui'
import type { ReactNode } from 'react'

import { Icon } from '@/components/common/icons'
import type { GatewaySummary } from '@/types/api'

export function WallPanel({
  as: Element = 'div',
  className = '',
  children,
}: {
  as?: 'div' | 'article'
  className?: string
  children: ReactNode
}) {
  return (
    <Element
      className={`rounded-xl border border-(--line) bg-linear-to-b from-[#0b2038]/95 to-[#061324]/98 shadow-(--shadow-panel) ${className}`}
    >
      {children}
    </Element>
  )
}

export const fleetStates = [
  {
    id: 'online',
    label: '在线',
    color: 'text-emerald-300',
    bar: 'bg-emerald-400',
  },
  {
    id: 'offline',
    label: '离线',
    color: 'text-amber-300',
    bar: 'bg-amber-400',
  },
  {
    id: 'unknown',
    label: '状态未知',
    color: 'text-sky-200',
    bar: 'bg-sky-300',
  },
] as const

function HealthBar({
  segments,
}: {
  segments: { value: number; className: string; label: string }[]
}) {
  const sum = segments.reduce((acc, item) => acc + item.value, 0)
  if (!sum) {
    return (
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-white/8" />
    )
  }
  return (
    <div
      className="flex h-1.5 w-full overflow-hidden rounded-full bg-white/8"
      role="img"
      aria-label={segments.map((s) => `${s.label} ${s.value}`).join('，')}
    >
      {segments.map(
        (segment) =>
          segment.value > 0 && (
            <div
              key={segment.label}
              className={`h-full transition-all duration-300 ${segment.className}`}
              style={{ width: `${(segment.value / sum) * 100}%` }}
            />
          ),
      )}
    </div>
  )
}

function TelemetryCard({
  icon,
  title,
  primary,
  primaryLabel,
  items,
  segments,
}: {
  icon: string
  title: string
  primary: number
  primaryLabel: string
  items: ReadonlyArray<readonly [string, number, string?]>
  segments?: { value: number; className: string; label: string }[]
}) {
  return (
    <WallPanel className="flex flex-col justify-between gap-3 p-4">
      <div className="flex items-start justify-between gap-2">
        <div className="flex items-center gap-2 text-xs font-semibold tracking-wider text-cyan-200/90">
          <span className="grid size-6 place-items-center rounded-md bg-(--accent-soft) text-(--accent)">
            <Icon name={icon} size={14} />
          </span>
          {title}
        </div>
        <div className="text-right">
          <MonoText as="div" className="text-xl leading-none font-bold text-white">
            {primary}
          </MonoText>
          <span className="text-[11px] text-(--muted)">{primaryLabel}</span>
        </div>
      </div>
      {segments && <HealthBar segments={segments} />}
      <dl className="grid grid-cols-2 gap-2 border-t border-(--line)/70 pt-2.5">
        {items.map(([label, count, color]) => (
          <div key={label} className="flex items-baseline justify-between gap-1.5">
            <dt className="truncate text-xs text-(--muted)">{label}</dt>
            <MonoText
              as="dd"
              className={`text-sm font-semibold ${color ?? 'text-cyan-100'}`}
            >
              {count}
            </MonoText>
          </div>
        ))}
      </dl>
    </WallPanel>
  )
}

export function WallOverview({
  rows,
  filter,
  select,
}: {
  rows: GatewaySummary[]
  filter: string
  select: (state: string) => void
}) {
  const total = (
    key: keyof GatewaySummary['status'] &
      (
        | 'device_total'
        | 'connection_total'
        | 'property_total'
        | 'connection_issues'
        | 'connection_unknown'
        | 'property_issues'
        | 'property_unknown'
      ),
  ) => rows.reduce((sum, row) => sum + row.status[key], 0)

  const onlineCount = rows.filter((r) => r.status.connection === 'online').length
  const onlineRate = rows.length ? Math.round((onlineCount / rows.length) * 100) : 0

  const connTotal = total('connection_total')
  const connIssues = total('connection_issues')
  const connUnknown = total('connection_unknown')
  const connOk = Math.max(0, connTotal - connIssues - connUnknown)

  const propTotal = total('property_total')
  const propIssues = total('property_issues')
  const propUnknown = total('property_unknown')
  const propOk = Math.max(0, propTotal - propIssues - propUnknown)

  const cacheHealthy = rows.filter(
    (row) => row.status.collection_database === 'ok',
  ).length
  const cacheUnknown = rows.filter(
    (row) => row.status.collection_database === 'unknown',
  ).length
  const cacheIssues = Math.max(0, rows.length - cacheHealthy - cacheUnknown)

  const circumference = 2 * Math.PI * 40
  const strokeOffset = circumference * (1 - onlineRate / 100)

  return (
    <section
      aria-label="网关汇总"
      className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(300px,1.05fr)_minmax(0,2fr)]"
    >
      <WallPanel className="relative flex flex-col justify-between gap-4 p-4">
        <div className="flex items-center gap-4">
          <div className="relative grid size-24 shrink-0 place-items-center">
            <svg className="size-24 -rotate-90" viewBox="0 0 96 96" aria-hidden="true">
              <circle
                cx="48"
                cy="48"
                r="40"
                fill="none"
                stroke="currentColor"
                strokeWidth="7"
                className="text-white/8"
              />
              <circle
                cx="48"
                cy="48"
                r="40"
                fill="none"
                stroke="currentColor"
                strokeWidth="7"
                strokeLinecap="round"
                strokeDasharray={circumference}
                strokeDashoffset={strokeOffset}
                className="text-(--accent) transition-all duration-500"
              />
            </svg>
            <div className="absolute inset-0 grid place-content-center text-center">
              <MonoText as="strong" className="text-xl leading-none font-bold text-white">
                {onlineRate}%
              </MonoText>
              <span className="mt-1 text-[11px] text-(--muted)">在线率</span>
            </div>
          </div>
          <div className="min-w-0 flex-1 space-y-2">
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-xs font-semibold tracking-wider text-cyan-200/90">
                网关集群状态
              </span>
              <button
                type="button"
                onClick={() => select('all')}
                className={`cursor-pointer rounded-md px-2 py-0.5 text-xs font-medium transition-colors ${filter === 'all' ? 'bg-(--accent-soft) text-(--accent)' : 'text-(--muted) hover:text-white'}`}
              >
                全部{' '}
                <MonoText as="strong" className="font-bold">
                  {rows.length}
                </MonoText>
              </button>
            </div>
            <div className="grid grid-cols-3 gap-2">
              {fleetStates.map(({ id, label, color, bar }) => {
                const count = rows.filter(
                  ({ status }) => status.connection === id,
                ).length
                const ratio = rows.length ? (count / rows.length) * 100 : 0
                return (
                  <button
                    key={id}
                    type="button"
                    aria-pressed={filter === id}
                    onClick={() => select(filter === id ? 'all' : id)}
                    className={`group flex cursor-pointer flex-col gap-1.5 rounded-lg border border-(--line) bg-(--surface-sunken)/85 p-2.5 text-left transition-all duration-150 hover:border-(--accent)/75 aria-pressed:border-(--accent) aria-pressed:bg-[#103c56] ${color}`}
                  >
                    <div className="flex items-baseline justify-between gap-1">
                      <span className="text-[11px] font-medium">{label}</span>
                      <MonoText as="strong" className="text-lg leading-none font-bold">
                        {count}
                      </MonoText>
                    </div>
                    <div className="h-1 w-full overflow-hidden rounded-full bg-white/10">
                      <div
                        className={`h-full rounded-full transition-all duration-300 ${bar}`}
                        style={{ width: `${ratio}%` }}
                      />
                    </div>
                  </button>
                )
              })}
            </div>
          </div>
        </div>
      </WallPanel>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <TelemetryCard
          icon="cpu"
          title="采集规模"
          primary={total('device_total')}
          primaryLabel="设备总数"
          items={[
            ['通信配置', connTotal],
            ['采集功能', propTotal],
          ]}
        />
        <TelemetryCard
          icon="link"
          title="连接诊断"
          primary={connTotal}
          primaryLabel="总连接数"
          items={[
            ['异常连接', connIssues, connIssues ? 'text-amber-300' : undefined],
            ['未知连接', connUnknown, 'text-sky-200'],
          ]}
          segments={[
            { value: connOk, className: 'bg-emerald-400', label: '正常' },
            { value: connUnknown, className: 'bg-sky-400/70', label: '未知' },
            { value: connIssues, className: 'bg-amber-400', label: '异常' },
          ]}
        />
        <TelemetryCard
          icon="activity"
          title="采集质量"
          primary={propTotal}
          primaryLabel="总功能数"
          items={[
            ['异常功能', propIssues, propIssues ? 'text-amber-300' : undefined],
            ['未知功能', propUnknown, 'text-sky-200'],
          ]}
          segments={[
            { value: propOk, className: 'bg-emerald-400', label: '正常' },
            { value: propUnknown, className: 'bg-sky-400/70', label: '未知' },
            { value: propIssues, className: 'bg-amber-400', label: '异常' },
          ]}
        />
        <TelemetryCard
          icon="database"
          title="补传缓存"
          primary={cacheHealthy}
          primaryLabel="正常网关"
          items={[
            ['异常', cacheIssues, cacheIssues ? 'text-amber-300' : undefined],
            ['未知', cacheUnknown, 'text-sky-200'],
          ]}
          segments={[
            { value: cacheHealthy, className: 'bg-emerald-400', label: '正常' },
            { value: cacheUnknown, className: 'bg-sky-400/70', label: '未知' },
            { value: cacheIssues, className: 'bg-amber-400', label: '异常' },
          ]}
        />
      </div>
    </section>
  )
}
