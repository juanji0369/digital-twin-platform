import { Button, Panel } from '@/components/ui'
import { protocolName } from '@/lib/format'
import type { Device } from '@/types/api'
import { Icon } from '@/components/common/icons'

const itemStyle =
  'flex w-full items-center gap-2 rounded-md p-2 text-left text-sm wrap-anywhere hover:bg-(--canvas) aria-pressed:bg-(--accent-soft) aria-pressed:text-(--accent)'

export type Selection = {
  device: number
  channel?: number
  request?: number
  point?: number
}

export function ConfigurationTree({
  devices,
  selected,
  select,
  addDevice,
}: {
  devices: Device[]
  selected: Selection | null
  select: (value: Selection) => void
  addDevice: () => void
}) {
  return (
    <Panel as="section" className="min-w-0 space-y-4 p-4">
      <header className="flex flex-wrap items-start justify-between gap-2">
        <h2 className="text-lg font-semibold wrap-anywhere">配置结构</h2>
        <Button onClick={addDevice}>添加设备</Button>
      </header>
      {devices.length === 0 && <p className="text-(--muted)">草稿尚无设备。</p>}
      {devices.map((item, di) => (
        <div className="min-w-0" key={item.id}>
          <button
            className={itemStyle}
            aria-pressed={
              selected?.device === di && selected.channel === undefined
            }
            onClick={() => select({ device: di })}
          >
            <Icon name="cpu" size={15} />
            {item.remark || item.id || '新设备'}
          </button>
          {item.communication.map((channel, ci) => (
            <div className="ml-3" key={channel.id}>
              <button
                className={itemStyle}
                aria-pressed={
                  selected?.device === di &&
                  selected.channel === ci &&
                  selected.request === undefined &&
                  selected.point === undefined
                }
                onClick={() => select({ device: di, channel: ci })}
              >
                <Icon name="link" size={14} />
                {protocolName[channel.protocol]}
              </button>
              {channel.requests?.map((req, ri) => (
                <div key={req.id} className="ml-3">
                  <button
                    className={itemStyle}
                    aria-pressed={
                      selected?.device === di &&
                      selected.channel === ci &&
                      selected.request === ri &&
                      selected.point === undefined
                    }
                    onClick={() =>
                      select({ device: di, channel: ci, request: ri })
                    }
                  >
                    轮询请求 {req.id}
                  </button>
                  {req.properties.map((point, pi) => (
                    <button
                      key={point.id}
                      className={itemStyle + ' pl-5'}
                      aria-pressed={
                        selected?.device === di &&
                        selected.channel === ci &&
                        selected.request === ri &&
                        selected.point === pi
                      }
                      onClick={() =>
                        select({
                          device: di,
                          channel: ci,
                          request: ri,
                          point: pi,
                        })
                      }
                    >
                      <Icon name="activity" size={13} />
                      {point.remark || point.id}
                    </button>
                  ))}
                </div>
              ))}
              {channel.subscriptions?.map((point, pi) => (
                <button
                  key={point.id}
                  className={itemStyle + ' pl-5'}
                  aria-pressed={
                    selected?.device === di &&
                    selected.channel === ci &&
                    selected.request === undefined &&
                    selected.point === pi
                  }
                  onClick={() => select({ device: di, channel: ci, point: pi })}
                >
                  <Icon name="activity" size={13} />
                  订阅 · {point.remark || point.id}
                </button>
              ))}
            </div>
          ))}
        </div>
      ))}
    </Panel>
  )
}
