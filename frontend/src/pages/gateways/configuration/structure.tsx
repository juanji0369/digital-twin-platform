import {
  Button,
  EmptyState,
  FieldGrid,
  FieldLabel,
  Input,
  Label,
  MonoText,
  Panel,
  Select,
} from '@/components/ui'
import { useState } from 'react'
import { protocolName } from '@/lib/format'
import type {
  Configuration,
  Channel,
  Device,
  Point,
  Protocol,
} from '@/types/api'
import { Icon } from '@/components/common/icons'
import { PointEditor, ProtocolFields, TCPRequestEditor } from './fields'
import {
  communicationId,
  connections,
  defaultConnection,
  defaultPoint,
  tcpRequests,
} from './protocol'
import { ConfigurationTree } from './tree'
import type { Selection } from './tree'

export function ConfigurationStructure({
  config,
  apply,
}: {
  config: Configuration
  apply: (change: (current: Configuration) => Configuration) => void
}) {
  const [selected, select] = useState<Selection | null>(null)
  const d = selected ? config.devices[selected.device] : undefined
  const c =
    d && selected?.channel !== undefined
      ? d.communication[selected.channel]
      : undefined
  const p =
    c && selected?.point !== undefined
      ? c.properties[selected.point]
      : undefined
  const mutateDevice = (idx: number, fn: (device: Device) => Device) =>
    apply((draft) => ({
      ...draft,
      devices: draft.devices.map((item, index) =>
        index === idx ? fn(item) : item,
      ),
    }))
  const mutateChannel = (
    di: number,
    ci: number,
    fn: (channel: Channel) => Channel,
  ) =>
    mutateDevice(di, (item) => ({
      ...item,
      communication: item.communication.map((channel, index) =>
        index === ci ? fn(channel) : channel,
      ),
    }))
  const mutatePoint = (value: Point) => {
    if (selected?.channel === undefined || selected.point === undefined) return
    mutateChannel(selected.device, selected.channel, (item) => ({
      ...item,
      properties: item.properties.map((point, i) =>
        i === selected.point ? value : point,
      ),
    }))
  }
  const addDevice = () => {
    select({ device: config.devices.length })
    apply((draft) => ({
      ...draft,
      devices: [
        ...draft.devices,
        {
          id: crypto.randomUUID(),
          gatewayId: config.gatewayId,
          communication: [],
        },
      ],
    }))
  }
  const addChannel = () => {
    if (!selected || !d) return
    select({ device: selected.device, channel: d.communication.length })
    mutateDevice(selected.device, (device) => ({
      ...device,
      communication: [
        ...device.communication,
        {
          id: crypto.randomUUID(),
          protocol: 'TCP',
          config: defaultConnection('TCP'),
          properties: [],
        },
      ],
    }))
  }
  const addPoint = () => {
    if (selected?.channel === undefined || !c) return
    select({
      device: selected.device,
      channel: selected.channel,
      point: c.properties.length,
    })
    mutateChannel(selected.device, selected.channel, (channel) => ({
      ...channel,
      properties: [
        ...channel.properties,
        defaultPoint(
          channel.protocol,
          undefined,
          tcpRequests(channel.config)[0]?.id,
        ),
      ],
    }))
  }
  const remove = () => {
    if (!selected) return
    const { device, channel, point } = selected
    if (channel === undefined) {
      apply((draft) => ({
        ...draft,
        devices: draft.devices.filter((_, i) => i !== device),
      }))
      select(null)
    } else if (point === undefined) {
      mutateDevice(device, (item) => ({
        ...item,
        communication: item.communication.filter((_, i) => i !== channel),
      }))
      select({ device })
    } else {
      mutateChannel(device, channel, (item) => ({
        ...item,
        properties: item.properties.filter((_, i) => i !== point),
      }))
      select({ device, channel })
    }
  }

  return (
    <div className="grid grid-cols-[minmax(220px,1fr)_minmax(0,3fr)] items-start gap-4">
      <ConfigurationTree
        devices={config.devices}
        selected={selected}
        select={select}
        addDevice={addDevice}
      />
      <Panel as="section" className="min-w-0 space-y-4 p-4">
        {!d || !selected ? (
          <EmptyState>
            <Icon name="edit" size={28} />
            <h3 className="font-medium wrap-anywhere">选择要编辑的对象</h3>
          </EmptyState>
        ) : (
          <>
            <header className="flex flex-wrap items-start justify-between gap-2">
              <div>
                <h2 className="text-lg font-semibold wrap-anywhere">
                  {p ? '采集功能' : c ? '通信配置' : '设备'}
                </h2>
                <MonoText as="p" className="text-(--muted)">
                  {p?.id ?? (c ? communicationId(c) : d.id)}
                </MonoText>
              </div>
              <Button variant="danger" onClick={remove}>
                删除{p ? '功能' : c ? '通信配置' : '设备'}
              </Button>
            </header>
            {p && c ? (
              <PointEditor point={p} channel={c} onChange={mutatePoint} />
            ) : c && selected.channel !== undefined ? (
              <>
                <FieldGrid>
                  <Label>
                    <FieldLabel required>协议</FieldLabel>
                    <Select
                      required
                      value={c.protocol}
                      onChange={(e) => {
                        const protocol = e.target.value as Protocol
                        const connectionConfig = defaultConnection(protocol)
                        mutateChannel(
                          selected.device,
                          selected.channel!,
                          (channel) => ({
                            ...channel,
                            protocol,
                            config: connectionConfig,
                            properties: channel.properties.map((point) => ({
                              ...point,
                              ...defaultPoint(
                                protocol,
                                point.id,
                                tcpRequests(connectionConfig)[0]?.id,
                              ),
                              remark: point.remark,
                              unit: point.unit,
                              storeHistory: point.storeHistory,
                              transformType: point.transformType,
                            })),
                          }),
                        )
                      }}
                    >
                      {Object.entries(protocolName).map(([code, name]) => (
                        <option value={code} key={code}>
                          {name}
                        </option>
                      ))}
                    </Select>
                  </Label>
                </FieldGrid>
                <ProtocolFields
                  values={c.config}
                  fields={connections[c.protocol]}
                  change={(connectionConfig) =>
                    mutateChannel(
                      selected.device,
                      selected.channel!,
                      (channel) => ({ ...channel, config: connectionConfig }),
                    )
                  }
                />
                {c.protocol === 'TCP_CLIENT' && (
                  <TCPRequestEditor
                    channel={c}
                    onChange={(channel) =>
                      mutateChannel(
                        selected.device,
                        selected.channel!,
                        () => channel,
                      )
                    }
                  />
                )}
                <Button onClick={addPoint}>添加功能</Button>
              </>
            ) : (
              <>
                <FieldGrid>
                  <Label>
                    显示名称
                    <Input
                      value={d.remark ?? ''}
                      onChange={(e) => {
                        const remark = e.target.value
                        mutateDevice(selected.device, (item) => {
                          const next = { ...item }
                          if (remark === '') delete next.remark
                          else next.remark = remark
                          return next
                        })
                      }}
                    />
                  </Label>
                </FieldGrid>
                <Button onClick={addChannel}>添加通信配置</Button>
              </>
            )}
          </>
        )}
      </Panel>
    </div>
  )
}
