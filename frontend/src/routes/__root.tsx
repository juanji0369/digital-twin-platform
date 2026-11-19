import { Outlet, createRootRoute } from '@tanstack/react-router'
import '@/styles.css'
import '@/shared/ui.css'

export const Route = createRootRoute({ component: Outlet })
