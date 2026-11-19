import { protocolName } from '@/monitoring/api'
import type { Device } from '@/monitoring/api'
import { Icon } from '@/monitoring/icons'

export type Selection = { device: number; channel?: number; point?: number }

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
    <section className="surface tree">
      <header>
        <h2>配置结构</h2>
        <button className="secondary" onClick={addDevice}>
          添加设备
        </button>
      </header>
      {devices.length === 0 && <p className="muted">草稿尚无设备。</p>}
      {devices.map((item, di) => (
        <div className="tree-device" key={item.id}>
          <button
            className={
              selected?.device === di && selected.channel === undefined
                ? 'chosen'
                : ''
            }
            onClick={() => select({ device: di })}
          >
            <Icon name="cpu" size={15} />
            {item.remark || item.id || '新设备'}
          </button>
          {item.communication.map((channel, ci) => (
            <div className="tree-channel" key={channel.id}>
              <button
                className={
                  selected?.device === di &&
                  selected.channel === ci &&
                  selected.point === undefined
                    ? 'chosen'
                    : ''
                }
                onClick={() => select({ device: di, channel: ci })}
              >
                <Icon name="link" size={14} />
                {protocolName[channel.protocol]}
                <small>{channel.properties.length}</small>
              </button>
              {channel.properties.map((point, pi) => (
                <button
                  key={point.id}
                  className={
                    'tree-point ' +
                    (selected?.device === di &&
                    selected.channel === ci &&
                    selected.point === pi
                      ? 'chosen'
                      : '')
                  }
                  onClick={() => select({ device: di, channel: ci, point: pi })}
                >
                  <Icon name="activity" size={13} />
                  {point.remark || point.id}
                </button>
              ))}
            </div>
          ))}
        </div>
      ))}
    </section>
  )
}
