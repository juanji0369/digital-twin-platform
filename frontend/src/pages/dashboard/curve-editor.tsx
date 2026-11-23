import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  EmptyState,
  Label,
  SearchField,
  Select,
} from '@/components/ui'
import type { DialogHandle } from '@/components/ui'
import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Icon } from '@/components/common/icons'
import { api, messageFor } from '@/lib/api'
import type { GatewaySummary } from '@/types/api'
import type { CurveSubscription } from './feed'

export function CurveEditor({
  rows,
  groups,
  save,
  cancel,
}: {
  rows: GatewaySummary[]
  groups: CurveSubscription[]
  save: (v: CurveSubscription[]) => void
  cancel: () => void
}) {
  const [selected, setSelected] = useState(groups)
  const [requestedGateway, setGateway] = useState('')
  const [keyword, setKeyword] = useState('')
  const gateways = new Map(rows.map((row) => [row.gatewayId, row.name]))
  for (const group of groups) {
    if (!gateways.has(group.gatewayId))
      gateways.set(group.gatewayId, group.gatewayId)
  }
  const gateway = gateways.has(requestedGateway)
    ? requestedGateway
    : (groups.at(0)?.gatewayId ?? rows.at(0)?.gatewayId ?? '')
  const dialog = useRef<DialogHandle>(null)
  const { data, error, isFetching, refetch } = useQuery({
    queryKey: ['properties', gateway],
    enabled: !!gateway,
    retry: false,
    queryFn: ({ signal }) =>
      api<{
        devices: {
          deviceId: string
          name: string
          properties: { propertyId: string; name: string }[]
        }[]
      }>('/dashboard/gateways/' + encodeURIComponent(gateway) + '/properties', {
        signal,
      }),
  })

  function toggle(
    gatewayId: string,
    device: string,
    property: string,
    checked: boolean,
  ) {
    setSelected((old) => {
      const others = old.filter((group) => group.gatewayId !== gatewayId)
      const devices =
        old.find((group) => group.gatewayId === gatewayId)?.devices ?? []
      const remaining = devices.filter((item) => item.deviceId !== device)
      const properties = (
        devices.find((item) => item.deviceId === device)?.properties ?? []
      ).filter((id) => id !== property)
      if (checked) properties.push(property)
      if (properties.length) remaining.push({ deviceId: device, properties })
      if (remaining.length) others.push({ gatewayId, devices: remaining })
      return others
    })
  }

  const selection = selected.find((group) => group.gatewayId === gateway)
  const term = keyword.trim().toLowerCase()
  const matches = data?.devices
    .map((device) => ({
      ...device,
      properties: device.properties.filter((property) =>
        [device.name, device.deviceId, property.name, property.propertyId]
          .join(' ')
          .toLowerCase()
          .includes(term),
      ),
    }))
    .filter((device) => device.properties.length)
  const count = selected
    .flatMap((group) => group.devices)
    .reduce((sum, device) => sum + device.properties.length, 0)
  return (
    <Dialog
      ref={dialog}
      autoOpen
      aria-labelledby="curve-editor-title"
      size="wide"
      onClose={cancel}
    >
      <header className="border-b border-(--line) px-6 py-4">
        <h2 id="curve-editor-title" className="text-lg font-semibold">
          配置曲线
        </h2>
        <p className="text-(--muted) text-sm">选择网关和要显示读数的功能。</p>
      </header>
      <div className="grid grid-cols-[minmax(0,1.45fr)_minmax(0,1fr)] border-b border-(--line)">
        <div className="grid content-start gap-3.5 px-6 py-4">
          {gateways.size ? (
            <>
              <Label>
                网关
                <Select
                  name="curve-gateway"
                  value={gateway}
                  onChange={(e) => {
                    setGateway(e.target.value)
                    setKeyword('')
                  }}
                >
                  {Array.from(gateways, ([id, name]) => (
                    <option key={id} value={id}>
                      {name === id ? id : `${name}（${id}）`}
                    </option>
                  ))}
                </Select>
              </Label>
              {isFetching && (
                <p role="status" className="text-(--muted) text-sm">
                  正在加载功能目录…
                </p>
              )}
              {error && (
                <div className="space-y-2">
                  <Alert>{messageFor(error)}</Alert>
                  <Button onClick={() => void refetch()}>重新加载</Button>
                </div>
              )}
              {data?.devices.some((device) => device.properties.length) && (
                <SearchField
                  label="搜索采集功能"
                  icon={<Icon name="search" size={17} />}
                  name="curve-search"
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                  placeholder="搜索设备或采集功能…"
                />
              )}
              {matches?.length === 0 && (
                <EmptyState as="p">
                  {term ? '没有匹配的功能。' : '该网关暂无已发布的功能。'}
                </EmptyState>
              )}
              <div className="grid max-h-[44vh] gap-3 overflow-y-auto px-1">
                {matches?.map((device) => (
                  <fieldset
                    className="min-w-0 rounded-lg border border-(--line) px-3 pt-0.5 pb-2"
                    key={device.deviceId}
                  >
                    <legend className="text-(--muted) max-w-full px-1.5 wrap-anywhere">
                      {device.name || device.deviceId}
                    </legend>
                    {device.properties.map((property) => (
                      <label
                        className="flex min-h-10 cursor-pointer items-center gap-2.5 px-1.5 wrap-anywhere hover:bg-(--canvas)"
                        key={property.propertyId}
                      >
                        <Checkbox
                          name="curve-property"
                          value={property.propertyId}
                          checked={
                            selection?.devices
                              .find((item) => item.deviceId === device.deviceId)
                              ?.properties.includes(property.propertyId) ??
                            false
                          }
                          onChange={(e) =>
                            toggle(
                              gateway,
                              device.deviceId,
                              property.propertyId,
                              e.target.checked,
                            )
                          }
                        />
                        <span>{property.name || property.propertyId}</span>
                      </label>
                    ))}
                  </fieldset>
                ))}
              </div>
              {selection && (
                <Button
                  variant="ghost"
                  className="justify-self-start"
                  onClick={() =>
                    setSelected((old) =>
                      old.filter((group) => group.gatewayId !== gateway),
                    )
                  }
                >
                  清空此网关的订阅
                </Button>
              )}
            </>
          ) : (
            <EmptyState as="p">有网关后即可选择功能。</EmptyState>
          )}
        </div>
        <aside
          className="min-w-0 space-y-3 border-l border-(--line) bg-(--canvas) px-5 py-4"
          aria-label="订阅预览"
        >
          <h3 className="text-sm font-semibold">已选功能</h3>
          {selected.length === 0 && (
            <p className="text-sm text-(--muted)">勾选功能后将在这里列出。</p>
          )}
          <ul className="max-h-[52vh] space-y-3 overflow-y-auto">
            {selected.map((group) => (
              <li key={group.gatewayId} className="space-y-1 wrap-anywhere">
                <h4 className="text-sm font-semibold text-(--accent)">
                  {gateways.get(group.gatewayId) ?? group.gatewayId}
                </h4>
                {group.devices.map((device) => (
                  <ul key={device.deviceId}>
                    {device.properties.map((property) => {
                      const entry =
                        group.gatewayId === gateway
                          ? data?.devices.find(
                              (item) => item.deviceId === device.deviceId,
                            )
                          : undefined
                      const name =
                        entry?.properties.find(
                          (item) => item.propertyId === property,
                        )?.name ?? property
                      return (
                        <li
                          key={property}
                          className="flex items-center justify-between gap-2 border-b border-(--line) py-1.5"
                        >
                          <span className="text-xs">
                            {entry?.name ?? device.deviceId} / {name}
                          </span>
                          <Button
                            variant="ghost"
                            aria-label={`移除 ${name}`}
                            onClick={() =>
                              toggle(
                                group.gatewayId,
                                device.deviceId,
                                property,
                                false,
                              )
                            }
                          >
                            移除
                          </Button>
                        </li>
                      )
                    })}
                  </ul>
                ))}
              </li>
            ))}
          </ul>
        </aside>
      </div>
      <footer className="flex items-center justify-between gap-3 px-6 py-4">
        <span className="text-(--muted) text-sm" role="status">
          已选 {count} 项
        </span>
        <div className="flex gap-2">
          <Button onClick={() => dialog.current?.close()}>取消</Button>
          <Button
            variant="primary"
            onClick={() => {
              dialog.current?.close()
              save(selected)
            }}
          >
            保存曲线配置
          </Button>
        </div>
      </footer>
    </Dialog>
  )
}
