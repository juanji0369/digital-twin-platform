import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  EmptyState,
  MonoText,
  SearchField,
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
  initialGateway,
  save,
  cancel,
}: {
  rows: GatewaySummary[]
  groups: CurveSubscription[]
  initialGateway?: string
  save: (v: CurveSubscription[]) => void
  cancel: () => void
}) {
  const [selected, setSelected] = useState(groups)
  const [requestedGateway, setGateway] = useState(initialGateway ?? '')
  const [keyword, setKeyword] = useState('')
  const gateways = new Map(
    rows.map((row) => [
      row.gatewayId,
      { name: row.name, state: row.status.connection },
    ]),
  )
  for (const group of groups) {
    if (!gateways.has(group.gatewayId))
      gateways.set(group.gatewayId, {
        name: group.gatewayId,
        state: 'unknown',
      })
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

  function toggleDeviceAll(
    gatewayId: string,
    deviceId: string,
    propertyIds: string[],
    checkAll: boolean,
  ) {
    setSelected((old) => {
      const others = old.filter((group) => group.gatewayId !== gatewayId)
      const devices =
        old.find((group) => group.gatewayId === gatewayId)?.devices ?? []
      const remaining = devices.filter((item) => item.deviceId !== deviceId)
      const existing =
        devices.find((item) => item.deviceId === deviceId)?.properties ?? []
      const nextProps = checkAll
        ? Array.from(new Set([...existing, ...propertyIds]))
        : existing.filter((id) => !propertyIds.includes(id))
      if (nextProps.length)
        remaining.push({ deviceId, properties: nextProps })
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
      <header className="flex items-center justify-between gap-4 border-b border-(--line) px-6 py-4">
        <div>
          <h2 id="curve-editor-title" className="text-lg font-semibold">
            配置实时曲线
          </h2>
          <p className="text-xs text-(--muted)">
            从左侧选择网关，勾选要订阅的设备功能，右侧可实时预览。
          </p>
        </div>
        <Button
          variant="ghost"
          className="min-h-8 px-2 py-1"
          aria-label="关闭"
          onClick={() => dialog.current?.close()}
        >
          <Icon name="close" size={16} />
        </Button>
      </header>

      <div className="grid grid-cols-1 border-b border-(--line) md:grid-cols-[minmax(12rem,0.9fr)_minmax(0,1.4fr)_minmax(13rem,1fr)]">
        {/* 左栏：网关列表 */}
        <aside
          className="border-b border-(--line) bg-(--surface-sunken)/50 p-3 md:border-e md:border-b-0"
          aria-label="选择网关"
        >
          <h3 className="mb-2 px-2 text-xs font-semibold tracking-wider text-(--muted)">
            网关列表 ({gateways.size})
          </h3>
          {gateways.size ? (
            <ul className="grid max-h-[48vh] gap-1 overflow-y-auto">
              {Array.from(gateways, ([id, info]) => {
                const gwCount =
                  selected
                    .find((g) => g.gatewayId === id)
                    ?.devices.reduce((s, d) => s + d.properties.length, 0) ?? 0
                const active = gateway === id
                const dotColor =
                  info.state === 'online'
                    ? 'bg-emerald-400'
                    : info.state === 'offline'
                      ? 'bg-amber-400'
                      : 'bg-sky-300'
                return (
                  <li key={id}>
                    <button
                      type="button"
                      onClick={() => {
                        setGateway(id)
                        setKeyword('')
                      }}
                      className={`flex w-full cursor-pointer items-center justify-between gap-2 rounded-lg px-2.5 py-2 text-left text-sm transition-colors ${active ? 'bg-(--accent-soft) font-semibold text-(--accent)' : 'text-(--ink) hover:bg-white/5'}`}
                    >
                      <span className="flex min-w-0 items-center gap-2">
                        <i
                          className={`size-2 shrink-0 rounded-full ${dotColor}`}
                          aria-hidden="true"
                        />
                        <span className="truncate">
                          {info.name === id ? id : info.name}
                        </span>
                      </span>
                      {gwCount > 0 && (
                        <MonoText className="shrink-0 rounded-full bg-(--accent)/20 px-1.5 py-0.5 text-[11px] text-(--accent)">
                          {gwCount}
                        </MonoText>
                      )}
                    </button>
                  </li>
                )
              })}
            </ul>
          ) : (
            <p className="px-2 py-4 text-xs text-(--muted)">暂无可用网关</p>
          )}
        </aside>

        {/* 中栏：设备与功能勾选 */}
        <div className="grid content-start gap-3 p-4">
          {gateway ? (
            <>
              {data?.devices.some((device) => device.properties.length) && (
                <SearchField
                  label="搜索采集功能"
                  icon={<Icon name="search" size={16} />}
                  name="curve-search"
                  value={keyword}
                  onChange={(e) => setKeyword(e.target.value)}
                  placeholder="搜索设备或功能名称…"
                />
              )}
              {isFetching && (
                <p role="status" className="text-sm text-(--muted)">
                  正在加载功能目录…
                </p>
              )}
              {error && (
                <div className="space-y-2">
                  <Alert>{messageFor(error)}</Alert>
                  <Button onClick={() => void refetch()}>重新加载</Button>
                </div>
              )}
              {matches?.length === 0 && (
                <EmptyState as="p">
                  {term ? '没有匹配的功能。' : '该网关暂无已发布的功能。'}
                </EmptyState>
              )}
              <div className="grid max-h-[44vh] gap-3 overflow-y-auto pe-1">
                {matches?.map((device) => {
                  const selectedProps =
                    selection?.devices.find(
                      (item) => item.deviceId === device.deviceId,
                    )?.properties ?? []
                  const visibleIds = device.properties.map((p) => p.propertyId)
                  const allSelected =
                    visibleIds.length > 0 &&
                    visibleIds.every((id) => selectedProps.includes(id))
                  return (
                    <fieldset
                      className="min-w-0 rounded-lg border border-(--line) bg-(--surface-sunken)/40 p-2.5"
                      key={device.deviceId}
                    >
                      <div className="mb-1.5 flex items-center justify-between gap-2 px-1">
                        <legend className="text-xs font-semibold text-(--muted) wrap-anywhere">
                          {device.name || device.deviceId}
                        </legend>
                        <Button
                          variant="ghost"
                          className="min-h-6 px-2 py-0.5 text-xs"
                          onClick={() =>
                            toggleDeviceAll(
                              gateway,
                              device.deviceId,
                              visibleIds,
                              !allSelected,
                            )
                          }
                        >
                          {allSelected ? '清空本设备' : '全选本设备'}
                        </Button>
                      </div>
                      <div className="grid gap-0.5">
                        {device.properties.map((property) => (
                          <label
                            className="flex min-h-9 cursor-pointer items-center gap-2.5 rounded-md px-2 py-1 text-sm wrap-anywhere transition-colors hover:bg-white/5"
                            key={property.propertyId}
                          >
                            <Checkbox
                              name="curve-property"
                              value={property.propertyId}
                              checked={selectedProps.includes(
                                property.propertyId,
                              )}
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
                      </div>
                    </fieldset>
                  )
                })}
              </div>
            </>
          ) : (
            <EmptyState as="p">有网关后即可选择功能。</EmptyState>
          )}
        </div>

        {/* 右栏：已选订阅预览 */}
        <aside
          className="min-w-0 space-y-3 border-t border-(--line) bg-(--surface-sunken)/60 p-4 md:border-t-0 md:border-s"
          aria-label="订阅预览"
        >
          <div className="flex items-center justify-between gap-2">
            <h3 className="text-xs font-semibold tracking-wider text-(--muted)">
              已选订阅 ({count})
            </h3>
            {count > 0 && (
              <Button
                variant="ghost"
                className="min-h-6 px-2 py-0.5 text-xs text-(--danger)"
                onClick={() => setSelected([])}
              >
                全部清空
              </Button>
            )}
          </div>
          {selected.length === 0 && (
            <p className="text-xs text-(--muted)">勾选功能后将在这里列出。</p>
          )}
          <ul className="max-h-[44vh] space-y-3 overflow-y-auto pe-1">
            {selected.map((group) => (
              <li key={group.gatewayId} className="space-y-1.5 wrap-anywhere">
                <h4 className="text-xs font-semibold text-(--accent)">
                  {gateways.get(group.gatewayId)?.name ?? group.gatewayId}
                </h4>
                {group.devices.map((device) => (
                  <ul key={device.deviceId} className="space-y-1">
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
                          className="flex items-center justify-between gap-2 rounded-md border border-(--line)/70 bg-(--paper) px-2.5 py-1.5"
                        >
                          <span className="truncate text-xs">
                            {entry?.name ?? device.deviceId} / {name}
                          </span>
                          <Button
                            variant="ghost"
                            className="min-h-6 px-1.5 py-0.5 text-xs"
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
                            <Icon name="close" size={12} />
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
        <span className="text-sm text-(--muted)" role="status">
          共选择 <MonoText className="font-semibold text-(--ink)">{count}</MonoText> 条曲线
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
