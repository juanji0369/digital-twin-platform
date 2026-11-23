import { createFileRoute } from '@tanstack/react-router'
import { Query } from '@/monitoring/history'

export const Route = createFileRoute('/_authenticated/management/events')({
  component: PlatformEvents,
})

function PlatformEvents() {
  return (
    <section className="space-y-4">
      <h1>平台事件</h1>
      <Query gateway="" kind="events" active />
    </section>
  )
}
