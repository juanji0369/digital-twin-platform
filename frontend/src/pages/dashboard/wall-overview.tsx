import fleetOrb from '@/assets/fleet-orb.jpg'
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
      className={`rounded-lg border border-cyan-400/60 bg-linear-to-b from-[#082841] to-[#06182f] shadow-[inset_0_0_16px_#12e7ff16,0_0_14px_#00c9ff22] ${className}`}
    >
      {children}
    </Element>
  )
}

export const fleetStates = [
  { id: 'online', label: '在线', color: 'text-emerald-300' },
  { id: 'offline', label: '离线', color: 'text-amber-300' },
  { id: 'unknown', label: '状态未知', color: 'text-sky-200' },
] as const

function Instrument({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <section className="relative min-w-0">
      <h2 className="mb-2.5 flex items-center gap-3 text-center text-base font-bold tracking-[.2em] text-cyan-200 before:h-px before:flex-1 before:bg-linear-to-r before:from-transparent before:to-cyan-300 after:h-px after:flex-1 after:bg-linear-to-l after:from-transparent after:to-cyan-300">
        {title}
      </h2>
      <WallPanel className="relative p-4 before:pointer-events-none before:absolute before:-top-px before:-left-px before:size-4 before:rounded-tl-lg before:border-t-2 before:border-l-2 before:border-cyan-200 after:pointer-events-none after:absolute after:-right-px after:-bottom-px after:size-4 after:rounded-br-lg after:border-r-2 after:border-b-2 after:border-cyan-200">
        {children}
      </WallPanel>
    </section>
  )
}

function Ledger({
  entries,
}: {
  entries: ReadonlyArray<readonly [string, number, string?]>
}) {
  return (
    <dl className="grid gap-1.5">
      {entries.map(([label, count, color]) => (
        <div
          key={label}
          className="flex items-center justify-between gap-2 rounded-sm border-l-2 border-cyan-400/55 bg-[#04162e] px-3 py-1.5"
        >
          <dt className="text-xs text-sky-200">{label}</dt>
          <MonoText
            as="dd"
            className={`text-lg leading-tight ${color ?? 'text-cyan-100'}`}
          >
            {count}
          </MonoText>
        </div>
      ))}
    </dl>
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
  const storage = [
    ['配置', 'config_database'],
    ['历史', 'collection_database'],
    ['日志', 'log_file'],
  ] as const
  const storageHealth = storage.map(([label, key]) => {
    const healthy = rows.filter(
      ({ status }) => status[key].toLowerCase() === 'ok',
    ).length
    const unknown = rows.filter(
      ({ status }) => status[key].toLowerCase() === 'unknown',
    ).length
    return { label, healthy, unknown, errors: rows.length - healthy - unknown }
  })

  return (
    <section
      aria-label="网关汇总"
      className="grid grid-cols-[minmax(0,1fr)_minmax(0,1.26fr)_minmax(0,1fr)] items-start gap-5"
    >
      <div className="grid gap-6">
        <Instrument title="采集规模">
          <Ledger
            entries={[
              ['设备总数', total('device_total')],
              ['通信配置', total('connection_total')],
              ['采集功能', total('property_total')],
            ]}
          />
        </Instrument>
        <Instrument title="连接诊断">
          <Ledger
            entries={[
              ['异常连接', total('connection_issues'), 'text-amber-300'],
              ['状态未知连接', total('connection_unknown'), 'text-sky-200'],
            ]}
          />
        </Instrument>
      </div>
      <div className="relative min-w-0">
        <div className="relative z-10 grid grid-cols-3 gap-2">
          {fleetStates.map(({ id, label, color }) => (
            <button
              key={id}
              aria-pressed={filter === id}
              onClick={() => select(filter === id ? 'all' : id)}
              className={`grid cursor-pointer grid-cols-[minmax(0,1fr)_auto] items-center gap-1 rounded-md border border-cyan-400/55 bg-linear-to-b from-[#0a3650] to-[#04162e] px-2.5 py-2 text-left shadow-[0_0_10px_#25edff20] hover:border-cyan-100 aria-pressed:border-cyan-100 aria-pressed:bg-[#114e68] ${color}`}
            >
              <span className="text-xs font-medium">{label}</span>
              <MonoText as="strong" className="text-xl leading-none">
                {rows.filter(({ status }) => status.connection === id).length}
              </MonoText>
            </button>
          ))}
        </div>
        <div className="relative -mt-1 isolate grid h-[clamp(19rem,27vw,24rem)] place-items-end overflow-hidden">
          <img
            className="pointer-events-none absolute inset-0 -z-10 size-full object-contain mix-blend-screen"
            src={fleetOrb}
            alt=""
            width="768"
            height="768"
          />
          <button
            onClick={() => select('all')}
            className="mb-1 ml-auto mr-auto flex cursor-pointer items-center gap-2 rounded-sm border border-cyan-300/70 bg-[#021024]/90 px-4 py-1.5 text-sm text-cyan-50 shadow-[0_0_14px_#12e7ff3b] hover:bg-cyan-950"
          >
            <Icon name="cpu" size={16} />
            网关总数{' '}
            <MonoText as="strong" className="text-lg text-cyan-200">
              {rows.length}
            </MonoText>
          </button>
        </div>
      </div>
      <div className="grid gap-6">
        <Instrument title="存储健康">
          <dl className="grid grid-cols-3 gap-2 text-center">
            {storageHealth.map(({ label, healthy, unknown, errors }) => {
              const size = rows.length || 1
              const goodEnd = (healthy / size) * 100
              const errorEnd = ((healthy + errors) / size) * 100
              return (
                <div key={label} className="min-w-0">
                  <dt
                    className="mx-auto grid size-[clamp(2.75rem,4.5vw,4.4rem)] place-items-center rounded-full bg-[#143b58] p-[3px] text-xs text-cyan-100"
                    style={
                      rows.length
                        ? {
                            backgroundImage: `conic-gradient(var(--good) 0 ${goodEnd}%, var(--warning) ${goodEnd}% ${errorEnd}%, var(--neutral) ${errorEnd}% 100%)`,
                          }
                        : undefined
                    }
                  >
                    <span className="grid size-full place-items-center rounded-full bg-[#051830]">
                      {label}
                    </span>
                  </dt>
                  <dd className="mt-1.5 text-xs leading-relaxed text-sky-200">
                    <span className="block text-emerald-300">
                      正常 {healthy}
                    </span>
                    <span className="block text-amber-300">异常 {errors}</span>
                    <span className="block">未知 {unknown}</span>
                  </dd>
                </div>
              )
            })}
          </dl>
        </Instrument>
        <Instrument title="采集质量">
          <Ledger
            entries={[
              ['异常功能', total('property_issues'), 'text-amber-300'],
              ['状态未知功能', total('property_unknown'), 'text-sky-200'],
            ]}
          />
        </Instrument>
      </div>
    </section>
  )
}
