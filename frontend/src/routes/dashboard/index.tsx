import { createFileRoute } from '@tanstack/react-router'
import { Dashboard } from '@/monitoring/dashboard/dashboard'

export const Route = createFileRoute('/dashboard/')({ component: Dashboard })
