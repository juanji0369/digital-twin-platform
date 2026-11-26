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
import { PointEditor, ProtocolFields } from './fields'
import {
  communicationId,
  connections,
  defaultConnection,
  defaultPoint,
  allPoints,
  canPoll,
  canSubscribe,
  newRequest,
  requestFields,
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
  const ri = selected?.request
  const request = ri === undefined ? undefined : c?.requests?.[ri]
  const points = request?.properties ?? c?.subscriptions ?? []
  const p = selected?.point === undefined ? undefined : points[selected.point]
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
  const editChannel = (change: (c: Channel) => Channel) => {
    if (selected?.channel !== undefined)
      mutateChannel(selected.device, selected.channel, change)
  }
  const updatePoints = (next: Point[]) =>
    editChannel((channel) =>
      ri === undefined
        ? { ...channel, subscriptions: next }
        : {
            ...channel,
            requests: channel.requests?.map((r, i) =>
              i === ri ? { ...r, properties: next } : r,
            ),
          },
    )
  const mutatePoint = (value: Point) =>
    updatePoints(
      points.map((point, i) => (i === selected?.point ? value : point)),
    )
  // 在同一通信配置内调整取值来源，沿用功能 ID、展示参数及历史关联。
  function movePoint(target: string) {
    if (!selected || !c || !p) return
    const targetRequest = target === '' ? undefined : Number(target)
    const targetPoints =
      targetRequest === undefined
        ? c.subscriptions
        : c.requests?.[targetRequest].properties
    const moved = { ...p, config: { ...p.config } }
    if (targetRequest !== undefined) delete moved.config.publishingInterval
    function relocate(items: Point[], owner: number | undefined) {
      if (owner === ri) return items.filter((item) => item.id !== moved.id)
      if (owner === targetRequest) return [...items, moved]
      return items
    }
    editChannel((channel) => ({
      ...channel,
      subscriptions: canSubscribe(channel.protocol)
        ? relocate(channel.subscriptions ?? [], undefined)
        : undefined,
      requests: channel.requests?.map((r, i) => ({
        ...r,
        properties: relocate(r.properties, i),
      })),
    }))
    select({
      ...selected,
      request: targetRequest,
      point: targetPoints?.length ?? 0,
    })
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
          subscriptions: [],
        },
      ],
    }))
  }
  const addPoint = () => {
    if (selected?.channel === undefined || !c) return
    select({ ...selected, point: points.length })
    updatePoints([
      ...points,
      defaultPoint(c.protocol, undefined, request?.functionCode),
    ])
  }
  const addRequest = () => {
    if (!c || !selected) return
    const items = c.requests ?? []
    let n = items.length + 1
    while (items.some((r) => r.id === 'req-' + n)) n++
    editChannel((channel) => ({
      ...channel,
      requests: [...items, newRequest(channel.protocol, 'req-' + n)],
    }))
    select({ ...selected, request: items.length })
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
    } else if (point !== undefined) {
      updatePoints(points.filter((_, i) => i !== point))
      select({ device, channel, request: ri })
    } else if (ri !== undefined) {
      editChannel((channelConfig) => ({
        ...channelConfig,
        requests: channelConfig.requests?.filter((_, i) => i !== ri),
      }))
      select({ device, channel })
    } else {
      mutateDevice(device, (item) => ({
        ...item,
        communication: item.communication.filter((_, i) => i !== channel),
      }))
      select({ device })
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
                  {p
                    ? '采集功能'
                    : request
                      ? '轮询请求'
                      : c
                        ? '通信配置'
                        : '设备'}
                </h2>
                <MonoText as="p" className="text-(--muted)">
                  {p?.id ?? request?.id ?? (c ? communicationId(c) : d.id)}
                </MonoText>
              </div>
              <Button variant="danger" onClick={remove}>
                删除{p ? '功能' : request ? '请求' : c ? '通信配置' : '设备'}
              </Button>
            </header>
            {p && c ? (
              <>
                {(c.requests?.length ?? 0) +
                  (canSubscribe(c.protocol) ? 1 : 0) >
                  1 && (
                  <Label>
                    取值来源
                    <Select
                      value={ri ?? ''}
                      onChange={(e) => movePoint(e.target.value)}
                    >
                      {canSubscribe(c.protocol) && (
                        <option value="">订阅</option>
                      )}
                      {c.requests?.map((r, i) => (
                        <option key={r.id} value={i}>
                          轮询请求 {r.id}
                        </option>
                      ))}
                    </Select>
                  </Label>
                )}
                <PointEditor
                  polling={!!request}
                  point={p}
                  channel={c}
                  onChange={mutatePoint}
                />
              </>
            ) : c && request ? (
              <>
                <ProtocolFields
                  values={request}
                  fields={requestFields(c.protocol)}
                  change={(fields) =>
                    editChannel((ch) => ({
                      ...ch,
                      requests: ch.requests?.map((r, i) =>
                        i === ri
                          ? { ...fields, id: r.id, properties: r.properties }
                          : r,
                      ),
                    }))
                  }
                />
                <Button onClick={addPoint}>添加取值功能</Button>
              </>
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
                        editChannel((channel) => {
                          const properties = allPoints(channel).map(
                            (point) => ({
                              ...point,
                              config: defaultPoint(protocol, point.id).config,
                            }),
                          )
                          return {
                            id: channel.id,
                            protocol,
                            config: connectionConfig,
                            ...(canPoll(protocol)
                              ? {
                                  requests: [
                                    {
                                      ...newRequest(protocol, 'req-1'),
                                      properties,
                                    },
                                  ],
                                }
                              : { subscriptions: properties }),
                          }
                        })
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
                {canPoll(c.protocol) && (
                  <Button onClick={addRequest}>添加轮询请求</Button>
                )}
                {canSubscribe(c.protocol) && (
                  <Button onClick={addPoint}>添加订阅功能</Button>
                )}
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
