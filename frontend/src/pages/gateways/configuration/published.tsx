import { useId, useRef, useState } from 'react'
import { Button, Dialog, EmptyState, MonoText } from '@/components/ui'
import type { DialogHandle } from '@/components/ui'
import { protocolName } from '@/lib/format'
import type { Channel, Configuration, ConfigView, Fields } from '@/types/api'
import { Icon } from '@/components/common/icons'
import {
  connections,
  points,
  read,
  tcpRequests,
  tcpRequestFields,
  visible,
} from './protocol'
import type { Field } from './protocol'

const number = new Intl.NumberFormat('zh-CN')
const commonPointFields: Field[] = [
  { key: 'displayScale', label: '展示乘数' },
  { key: 'transformType', label: '输出精度' },
  { key: 'samplingInterval', label: '轮询采样间隔 (ms)' },
  { key: 'storeHistory', label: '保存采集历史' },
]

function Values({ values, fields }: { values: Fields; fields: Field[] }) {
  const entries = fields.flatMap(({ key, label, kind }) => {
    const value = read(values, key)
    if (value === undefined || value === null || value === '') return []
    const text =
      typeof value === 'boolean' ? (value ? '是' : '否') : String(value)
    // 把不可见的分隔符显示为可读的转义字符。
    const display =
      kind === 'secret'
        ? '已设置'
        : /[\r\n\t]/.test(text) || text !== text.trim()
          ? JSON.stringify(text)
          : text
    return [
      {
        key,
        label,
        display,
        technical: kind !== 'secret' && typeof value !== 'boolean',
      },
    ]
  })
  if (!entries.length) return <p className="text-sm text-(--muted)">暂无参数</p>
  return (
    <dl className="grid grid-cols-3 gap-x-5 gap-y-3">
      {entries.map(({ key, label, display, technical }) => (
        <div key={key} className="min-w-0 border-t border-(--line) pt-2.5">
          <dt className="text-xs text-(--muted)">{label}</dt>
          <dd className="mt-1 text-sm font-medium wrap-anywhere">
            {technical ? (
              <MonoText translate="no">{display}</MonoText>
            ) : (
              display
            )}
          </dd>
        </div>
      ))}
    </dl>
  )
}

function ConfigurationJson({ config }: { config: Configuration }) {
  const dialog = useRef<DialogHandle>(null)
  const titleId = useId()
  return (
    <>
      <Button
        type="button"
        variant="ghost"
        aria-haspopup="dialog"
        onClick={() => dialog.current?.open()}
      >
        <Icon name="code" size={17} /> 原始 JSON
      </Button>
      <Dialog ref={dialog} size="xl" aria-labelledby={titleId}>
        <div className="flex items-center justify-between gap-4 border-b border-(--line) px-5 py-3">
          <h2 id={titleId} className="text-base font-semibold">
            原始配置 JSON
          </h2>
          <form method="dialog">
            <Button type="submit">关闭</Button>
          </form>
        </div>
        <pre
          tabIndex={0}
          aria-label="配置 JSON"
          translate="no"
          className="max-h-[65dvh] overflow-auto overscroll-contain bg-(--canvas) p-5 text-xs leading-relaxed focus-visible:-outline-offset-3"
        >
          {JSON.stringify(config, null, 2)}
        </pre>
      </Dialog>
    </>
  )
}

function ChannelDetails({ channel }: { channel: Channel }) {
  const pointGroup = useId()
  return (
    <div className="min-w-0 self-start">
      <section className="px-6 py-5">
        <h2 className="text-lg font-semibold tracking-tight">通信参数</h2>
        <MonoText
          as="p"
          className="mt-1 text-xs wrap-anywhere text-(--muted)"
          translate="no"
        >
          {channel.id}
        </MonoText>
        <div className="mt-4">
          <Values
            values={channel.config}
            fields={connections[channel.protocol]}
          />
        </div>
        {channel.protocol === 'TCP_CLIENT' &&
          tcpRequests(channel.config).map((request) => (
            <section key={request.id} className="mt-4">
              <h3 className="mb-2 font-semibold">采集请求 {request.id}</h3>
              <Values
                values={request}
                fields={tcpRequestFields.filter((field) =>
                  visible(field, request),
                )}
              />
            </section>
          ))}
      </section>
      <section className="border-t border-(--line) px-6 py-5">
        <h2 className="mb-3 flex items-baseline gap-3 text-base font-semibold">
          采集功能
          <span className="text-xs font-normal text-(--muted)">
            {number.format(channel.properties.length)} 项
          </span>
        </h2>
        {channel.properties.length ? (
          <div className="divide-y divide-(--line) rounded-lg border border-(--line)">
            {channel.properties.map((point, index) => (
              <details
                key={point.id}
                name={pointGroup}
                open={index === 0}
                className="group [content-visibility:auto]"
              >
                <summary className="flex min-h-10 cursor-pointer list-none items-center gap-2.5 rounded-md px-3 py-2 text-sm hover:bg-(--canvas) focus-visible:-outline-offset-2">
                  <span className="shrink-0 text-(--muted) group-open:rotate-90">
                    <Icon name="chevron" size={15} />
                  </span>
                  <span className="min-w-0 font-medium wrap-anywhere">
                    {point.remark || point.id}
                  </span>
                  {point.unit && (
                    <span
                      className="min-w-0 text-xs wrap-anywhere text-(--muted)"
                      translate="no"
                    >
                      {point.unit}
                    </span>
                  )}
                </summary>
                <div className="px-4 pt-1 pb-4">
                  {point.remark && (
                    <MonoText
                      as="p"
                      className="mb-3 text-xs wrap-anywhere text-(--muted)"
                      translate="no"
                    >
                      {point.id}
                    </MonoText>
                  )}
                  <Values
                    values={{
                      ...point.config,
                      displayScale: point.displayScale ?? 1,
                      transformType: point.transformType ?? 'float32',
                      samplingInterval: point.samplingInterval,
                      storeHistory: point.storeHistory ?? true,
                    }}
                    fields={[...points[channel.protocol], ...commonPointFields]}
                  />
                </div>
              </details>
            ))}
          </div>
        ) : (
          <p className="text-sm text-(--muted)">该通信配置暂无采集功能。</p>
        )}
      </section>
    </div>
  )
}

export function PublishedConfiguration({ view }: { view: ConfigView }) {
  const [selection, setSelection] = useState<{
    deviceId?: string
    channelId?: string
  }>()
  const { config, version } = view
  const device = config.devices.find((item) => item.id === selection?.deviceId)
  const selectedChannel = device?.communication.find(
    (item) => item.id === selection?.channelId,
  )
  const activeDevice = selectedChannel
    ? device
    : config.devices.find((item) => item.communication.length)
  const channel = selectedChannel ?? activeDevice?.communication[0]
  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-x-3 rounded-t-lg border-b border-(--line) bg-slate-50/80 px-3 py-1.5">
        <dl className="flex flex-wrap divide-x divide-(--line) py-1">
          <div className="flex items-baseline gap-2 px-3">
            <dt className="text-xs text-(--muted)">发布版本</dt>
            <dd className="text-sm font-semibold tabular-nums">
              {number.format(version)}
            </dd>
          </div>
          <div className="flex items-baseline gap-2 px-3">
            <dt className="text-xs text-(--muted)">上报间隔</dt>
            <dd className="text-sm font-semibold tabular-nums">
              {number.format(config.reportInterval)}&nbsp;ms
            </dd>
          </div>
          <div className="flex items-baseline gap-2 px-3">
            <dt className="text-xs text-(--muted)">设备数</dt>
            <dd className="text-sm font-semibold tabular-nums">
              {number.format(config.devices.length)}
            </dd>
          </div>
        </dl>
        <ConfigurationJson config={config} />
      </div>
      {config.devices.length ? (
        <div className="grid min-h-72 grid-cols-[clamp(12rem,24%,16rem)_minmax(0,1fr)]">
          <section className="min-w-0 border-r border-(--line) bg-slate-50/50 p-3">
            <h2 className="px-2.5 pt-2 pb-3 text-xs font-semibold text-(--muted)">
              设备与通信
            </h2>
            <ul className="space-y-4">
              {config.devices.map((item) => (
                <li key={item.id} className="[content-visibility:auto]">
                  <h3 className="flex items-start gap-2 px-2.5 pb-1.5 text-sm font-semibold wrap-anywhere">
                    <span className="mt-0.5 shrink-0 text-(--muted)">
                      <Icon name="cpu" size={15} />
                    </span>
                    {item.remark || item.id}
                  </h3>
                  {item.communication.length ? (
                    <ul className="space-y-0.5">
                      {item.communication.map((entry) => (
                        <li key={entry.id}>
                          <button
                            type="button"
                            aria-pressed={
                              activeDevice?.id === item.id &&
                              channel?.id === entry.id
                            }
                            onClick={() =>
                              setSelection({
                                deviceId: item.id,
                                channelId: entry.id,
                              })
                            }
                            className="block w-full cursor-pointer rounded-md border-l-2 border-transparent px-2.5 py-2 text-left hover:bg-slate-100 aria-pressed:border-(--accent) aria-pressed:bg-(--accent-soft) aria-pressed:text-(--accent)"
                          >
                            <span className="block text-sm font-semibold">
                              {protocolName[entry.protocol]}
                            </span>
                            <MonoText
                              className="mt-0.5 block text-xs wrap-anywhere text-(--muted)"
                              translate="no"
                            >
                              {entry.id}
                            </MonoText>
                          </button>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="px-2.5 text-xs text-(--muted)">
                      暂无通信配置
                    </p>
                  )}
                </li>
              ))}
            </ul>
          </section>
          {channel ? (
            <ChannelDetails
              key={`${activeDevice?.id}/${channel.id}`}
              channel={channel}
            />
          ) : (
            <EmptyState as="p">暂无已发布的通信配置。</EmptyState>
          )}
        </div>
      ) : (
        <EmptyState as="p">暂无已发布设备。</EmptyState>
      )}
    </>
  )
}
