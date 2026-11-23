import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { api, ApiError, pathFor } from '@/lib/api'
import type { ConfigView, Latest, Runtime, Sample, Status } from '@/types/api'

type Notify = () => void
type Link = 'connecting' | 'connected' | 'disconnected'
type Trend = ReadonlyArray<Sample>
type Reading = { latest?: Latest; trend: Trend }
type Meta = {
  link: Link
  status: Status | null
  config: ConfigView | null
  error: string
}
type Key = { device: string; property: string }
export const keyOf = (device: string, property: string) =>
  JSON.stringify([device, property])
const emptyTrend: Trend = Object.freeze([])
const emptyReading: Reading = { trend: emptyTrend }
const initial: Meta = {
  link: 'connecting',
  status: null,
  config: null,
  error: '',
}

type Data = {
  snapshot: { status: Status; records: Latest[] }
  recordsChanged: { records: Latest[] }
  connectionChanged: Pick<Status, 'connection'>
  runtimeChanged: { runtime: Runtime }
  configChanged: { version: number }
  error: { message: string; code: number }
}
type Push = {
  [T in keyof Data]: {
    type: T
    subscriptionId: string
    gatewayId: string
    data: Data[T]
  }
}[keyof Data]

export class GatewayView {
  readonly listeners = new Set<Notify>()
  readonly pointListeners = new Map<string, Set<Notify>>()
  readonly readings = new Map<string, Reading>()
  readonly pinned = new Set<string>()
  meta: Meta = initial
  hold = 0
  subscriptionId = ''
  private request?: AbortController

  constructor(
    readonly id: string,
    readonly instanceId: string,
  ) {}

  change(patch: Partial<Meta>) {
    this.meta = { ...this.meta, ...patch }
    this.listeners.forEach((notify) => notify())
  }

  reload = async () => {
    this.request?.abort()
    const ctrl = new AbortController()
    this.request = ctrl
    try {
      const startStatus = this.meta.status
      const [config, status] = await Promise.all([
        api<ConfigView>(pathFor(this.id) + '/config', { signal: ctrl.signal }),
        api<Status>(pathFor(this.id) + '/status', { signal: ctrl.signal }),
      ])
      if (ctrl.signal.aborted) return
      const allowed = new Set<string>()
      for (const device of config.config.devices) {
        if (!device.id) continue
        for (const channel of device.communication) {
          for (const point of channel.properties)
            allowed.add(keyOf(device.id, point.id))
        }
      }
      for (const key of this.readings.keys()) {
        if (!allowed.has(key)) {
          this.readings.delete(key)
          this.pointListeners.get(key)?.forEach((notify) => notify())
        }
      }
      this.change({
        config,
        error: '',
        status: {
          ...(this.meta.status === startStatus
            ? status
            : (this.meta.status ?? status)),
          // 快照和连接变化可能在 HTTP 请求期间到达，发布版本及设备数仍以配置响应为准。
          version: config.version,
          deviceTotal: config.config.devices.length,
        },
      })
    } catch (error) {
      if (!ctrl.signal.aborted) {
        if (error instanceof ApiError && error.code === 401) transport.expired()
        else
          this.change({
            error: error instanceof Error ? error.message : '无法加载配置',
          })
      }
    }
  }

  stop() {
    this.request?.abort()
  }

  point(device: string, property: string): Reading {
    return this.readings.get(keyOf(device, property)) ?? emptyReading
  }
  subscribePoint(key: Key, notify: Notify) {
    const id = keyOf(key.device, key.property)
    const group = this.pointListeners.get(id) ?? new Set()
    group.add(notify)
    this.pointListeners.set(id, group)
    return () => {
      group.delete(notify)
      if (!group.size) this.pointListeners.delete(id)
    }
  }
  setPinned(key: string, enabled: boolean) {
    if (enabled) this.pinned.add(key)
    else {
      this.pinned.delete(key)
      const previous = this.readings.get(key)
      if (previous)
        this.readings.set(key, { latest: previous.latest, trend: emptyTrend })
      this.pointListeners.get(key)?.forEach((notify) => notify())
    }
  }

  private applyRecords(items: Latest[], snapshot: boolean) {
    if (snapshot) {
      const received = new Set(
        items.map((item) => keyOf(item.deviceId, item.propertyId)),
      )
      for (const [key, reading] of this.readings) {
        if (received.has(key)) continue
        if (reading.trend.length)
          this.readings.set(key, { trend: reading.trend })
        else this.readings.delete(key)
        this.pointListeners.get(key)?.forEach((notify) => notify())
      }
    }
    for (const item of items) {
      const key = keyOf(item.deviceId, item.propertyId)
      const previous = this.readings.get(key) ?? emptyReading
      if (
        !snapshot &&
        previous.latest &&
        previous.latest.timestamp >= item.timestamp
      )
        continue
      // 快照更新最新值，曲线只收录固定之后收到的实时样本。
      const last = previous.trend.at(-1)
      const trend =
        this.pinned.has(key) &&
        !snapshot &&
        (!last || last.timestamp < item.timestamp)
          ? [...previous.trend.slice(-179), item]
          : previous.trend
      this.readings.set(key, { latest: item, trend })
      this.pointListeners.get(key)?.forEach((notify) => notify())
    }
  }
  receive(event: Push) {
    switch (event.type) {
      case 'snapshot':
        this.applyRecords(event.data.records, true)
        this.change({ status: event.data.status, link: 'connected' })
        void this.reload()
        break
      case 'recordsChanged':
        this.applyRecords(event.data.records, false)
        break
      case 'connectionChanged':
        if (this.meta.status)
          this.change({
            status: { ...this.meta.status, connection: event.data.connection },
          })
        break
      case 'runtimeChanged':
        if (this.meta.status)
          this.change({
            status: { ...this.meta.status, runtime: event.data.runtime },
          })
        break
      case 'configChanged':
        if (this.meta.status)
          this.change({
            status: { ...this.meta.status, version: event.data.version },
          })
        void this.reload()
        break
      case 'error':
        if (event.data.code === 401) transport.expired()
        this.change({ error: event.data.message })
    }
  }
}

class Transport {
  private views = new Map<string, GatewayView>()
  private socket?: WebSocket
  private timer?: ReturnType<typeof setTimeout>
  private delay = 500
  private sessionExpired?: Notify
  private checking = false
  private generation = 0

  session(onExpire?: Notify) {
    this.sessionExpired = onExpire
  }
  expired() {
    this.reset()
    this.sessionExpired?.()
  }

  reset() {
    this.generation++
    this.stop()
    this.views.forEach((view) => view.stop())
    this.views.clear()
  }

  view(id: string, instanceId: string) {
    let view = this.views.get(id)
    if (view?.instanceId !== instanceId) {
      view = new GatewayView(id, instanceId)
      this.views.set(id, view)
    }
    return view
  }

  acquire(view: GatewayView) {
    this.views.set(view.id, view)
    view.hold++
    if (view.hold === 1) {
      if (!view.meta.config) void view.reload()
      if (this.socket?.readyState === WebSocket.OPEN) this.subscribe(view)
      else this.open()
    }
    return () => {
      if (--view.hold) return
      if (this.socket?.readyState === WebSocket.OPEN && view.subscriptionId) {
        this.socket.send(
          JSON.stringify({
            type: 'unsubscribe',
            subscriptionId: view.subscriptionId,
            gatewayId: view.id,
          }),
        )
      }
      view.subscriptionId = ''
      view.stop()
      if (this.views.get(view.id) === view) this.views.delete(view.id)
      if (![...this.views.values()].some((v) => v.hold > 0)) this.stop()
    }
  }

  private active() {
    return [...this.views.values()].filter((v) => v.hold > 0)
  }

  private stop() {
    clearTimeout(this.timer)
    const socket = this.socket
    this.socket = undefined
    socket?.close()
  }

  private subscribe(view: GatewayView) {
    const subscriptionId = crypto.randomUUID()
    view.subscriptionId = subscriptionId
    this.socket?.send(
      JSON.stringify({ type: 'subscribe', subscriptionId, gatewayId: view.id }),
    )
  }

  private open() {
    if (this.socket || !this.active().length) return
    this.active().forEach((v) => v.change({ link: 'connecting' }))
    const url = new URL('/api/ws', window.location.href)
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:'
    const socket = new WebSocket(url)
    this.socket = socket
    socket.onopen = () => {
      if (this.socket !== socket) return
      this.delay = 500
      this.active().forEach((view) => this.subscribe(view))
    }
    socket.onmessage = (message) => {
      if (this.socket !== socket) return
      try {
        const push = JSON.parse(message.data as string) as Push
        const view = this.views.get(push.gatewayId)
        if (view?.hold && view.subscriptionId === push.subscriptionId)
          view.receive(push)
      } catch {
        socket.close()
      }
    }
    socket.onclose = () => {
      if (this.socket !== socket) return
      this.socket = undefined
      this.active().forEach((v) => {
        v.subscriptionId = ''
        v.change({ link: 'disconnected' })
      })
      void this.retry()
    }
  }
  private async retry() {
    if (this.checking) return
    this.checking = true
    const generation = this.generation
    try {
      await api('/management/session')
    } catch (error) {
      if (
        generation === this.generation &&
        error instanceof ApiError &&
        error.code === 401
      ) {
        this.expired()
        return
      }
    } finally {
      this.checking = false
    }
    if (generation !== this.generation || !this.active().length) return
    this.timer = setTimeout(() => this.open(), this.delay)
    this.delay = Math.min(this.delay * 2, 8000)
  }
}

export const transport = new Transport()

export function useGateway(view: GatewayView): Meta {
  useEffect(() => transport.acquire(view), [view])
  return useSyncExternalStore(
    (notify) => {
      view.listeners.add(notify)
      return () => view.listeners.delete(notify)
    },
    () => view.meta,
  )
}

export function usePoint(
  view: GatewayView,
  device: string,
  property: string,
): Reading {
  const subscribe = useCallback(
    (notify: Notify) => view.subscribePoint({ device, property }, notify),
    [view, device, property],
  )
  return useSyncExternalStore(subscribe, () => view.point(device, property))
}
