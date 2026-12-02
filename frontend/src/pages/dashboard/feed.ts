import type { Sample } from '@/types/api'

export type CurveSubscription = {
  gatewayId: string
  devices: { deviceId: string; properties: string[] }[]
}

export const pointKey = (gateway: string, device: string, property: string) =>
  JSON.stringify([gateway, device, property])
export function savedGroups(): CurveSubscription[] {
  try {
    const groups: CurveSubscription[] = JSON.parse(
      localStorage.getItem('dashboard.subscriptions') ?? '[]',
    )
    if (
      Array.isArray(groups) &&
      groups.every(
        (g) =>
          typeof g.gatewayId === 'string' &&
          Array.isArray(g.devices) &&
          g.devices.every(
            (d) =>
              typeof d.deviceId === 'string' &&
              Array.isArray(d.properties) &&
              d.properties.every((p) => typeof p === 'string'),
          ),
      )
    )
      return groups
  } catch {
    /* 无有效订阅时从空列表开始。 */
  }
  return []
}
export class CurveSeries {
  private listeners = new Set<() => void>()
  private samples: Sample[] = []
  subscribe = (f: () => void) => {
    this.listeners.add(f)
    return () => {
      this.listeners.delete(f)
    }
  }
  read = () => this.samples
  append(s: Sample) {
    this.samples = [
      ...this.samples.filter((v) => v.timestamp !== s.timestamp),
      s,
    ]
      .sort((a, b) => a.timestamp - b.timestamp)
      .slice(-180)
    for (const f of this.listeners) f()
  }
}
