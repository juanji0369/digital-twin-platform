import { RecordQuery } from '@/features/records/record-query'

export function PlatformEventsPage() {
  return (
    <section className="space-y-4">
      <h1 className="text-3xl font-semibold tracking-tight wrap-anywhere">
        平台事件
      </h1>
      <RecordQuery kind="events" />
    </section>
  )
}
