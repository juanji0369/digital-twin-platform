import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Navigation } from '@/shared/navigation'
import { Icon } from '@/monitoring/icons'

export function Management({ children }: { children: ReactNode }) {
  return (
    <div className="min-h-dvh bg-[var(--canvas)]">
      <Navigation />
      <div className="mx-auto grid max-w-[1600px] md:grid-cols-[190px_minmax(0,1fr)]">
        <aside className="border-b border-[var(--line)] px-4 py-3 md:border-r md:border-b-0 md:px-5 md:py-7">
          <nav aria-label="管理菜单" className="text-sm">
            <Link to="/management/gateways" className="nav-link">
              <Icon name="cpu" size={16} />
              网关管理
            </Link>
            <Link to="/management/events" className="nav-link">
              <Icon name="history" size={16} />
              平台事件
            </Link>
          </nav>
        </aside>
        <main className="min-w-0 p-4 sm:p-7 md:min-h-[calc(100dvh-58px)]">
          {children}
        </main>
      </div>
    </div>
  )
}
