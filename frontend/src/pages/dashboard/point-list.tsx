import { Button, DataTable, MonoText, ScrollArea } from '@/components/ui'
import { Fragment, memo, useEffect, useState } from 'react'
import { dateTime, protocolName, stateName } from '@/lib/format'
import type { Point, Protocol } from '@/types/api'
import { TrendChart } from '@/components/common/trend-chart'
import { keyOf, usePoint } from './gateway-live'
import type { GatewayView } from './gateway-live'

const valueFormat = new Intl.NumberFormat('zh-CN', {
  maximumSignificantDigits: 8,
})

type Binding = {
  device: string
  deviceName: string
  point: Point
  protocol: Protocol
}

export const PointList = memo(function PointList({
  view,
  username,
  points,
  loaded,
}: {
  view: GatewayView
  username: string
  points: Binding[]
  loaded: boolean
}) {
  if (!points.length)
    return (
      <p className="text-(--muted) p-4 text-sm">
        {loaded ? '暂无已发布的采集项。' : '正在加载采集项…'}
      </p>
    )
  return (
    <ScrollArea>
      <DataTable>
        <thead>
          <tr>
            <th>采集项</th>
            <th>最新值</th>
            <th>采集时间</th>
            <th>曲线</th>
          </tr>
        </thead>
        <tbody>
          {points.map((binding) => (
            <PointRow
              key={keyOf(binding.device, binding.point.id)}
              view={view}
              username={username}
              binding={binding}
            />
          ))}
        </tbody>
      </DataTable>
    </ScrollArea>
  )
})

function PointRow({
  view,
  username,
  binding,
}: {
  view: GatewayView
  username: string
  binding: Binding
}) {
  const { device, deviceName, point, protocol } = binding
  const id = keyOf(device, point.id)
  const preference =
    'monitoring:pin:' + JSON.stringify([username, view.id, device, point.id])
  const [pinned, setPinned] = useState(() => {
    try {
      return localStorage.getItem(preference) === '1'
    } catch {
      return false
    }
  })
  const { latest, trend } = usePoint(view, device, point.id)
  useEffect(() => {
    view.setPinned(id, pinned)
    if (pinned) return () => view.setPinned(id, false)
  }, [id, pinned, view])
  const toggle = () => {
    const next = !pinned
    view.setPinned(id, next)
    setPinned(next)
    try {
      if (next) localStorage.setItem(preference, '1')
      else localStorage.removeItem(preference)
    } catch {
      /* 浏览器禁用本地存储时，当前页面仍可固定采集项。 */
    }
  }
  const name = point.remark || point.id
  return (
    <Fragment>
      <tr>
        <td>
          <strong>{name}</strong>
          <p className="text-(--muted) text-xs">
            {deviceName} · {protocolName[protocol]}
          </p>
        </td>
        <MonoText as="td">
          {latest?.value !== undefined ? (
            <>
              {valueFormat.format(latest.value)} {point.unit}
            </>
          ) : latest?.code ? (
            <span className="text-orange-300">
              {stateName[latest.code] ?? latest.code}
            </span>
          ) : (
            '—'
          )}
        </MonoText>
        <td className="text-(--muted)">{dateTime(latest?.timestamp ?? 0)}</td>
        <td>
          <Button
            variant="ghost"
            className="whitespace-nowrap"
            aria-label={`${pinned ? '取消固定' : '固定'} ${name}`}
            aria-pressed={pinned}
            onClick={toggle}
          >
            {pinned ? '已固定' : '固定'}
          </Button>
        </td>
      </tr>
      {pinned && (
        <tr>
          <td colSpan={4}>
            <TrendChart variant="sparkline" samples={trend} />
          </td>
        </tr>
      )}
    </Fragment>
  )
}
