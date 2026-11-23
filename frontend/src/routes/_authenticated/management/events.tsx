import { createFileRoute } from '@tanstack/react-router'
import { PlatformEventsPage } from '@/pages/platform-events'

export const Route = createFileRoute('/_authenticated/management/events')({
  component: PlatformEventsPage,
})
