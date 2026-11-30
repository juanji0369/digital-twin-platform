import { Brand, ButtonLink, SkipLink } from '@/components/ui'
import type { ReactNode } from 'react'
import { Navigation } from '@/components/common/navigation'
import { Icon } from '@/components/common/icons'

export function Management({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-dvh grid-cols-1 bg-(--canvas) md:grid-cols-[224px_minmax(0,1fr)]">
      <SkipLink href="#management-main">跳到主要内容</SkipLink>
      <aside className="flex flex-col border-b border-white/10 bg-(--rail) px-3.5 py-3 text-[#eef6fe] [--accent:#38e8f5] [--muted:#9fb4c8] md:border-e md:border-b-0 md:pt-0 md:pb-6">
        <div className="flex items-center justify-between gap-4 md:block">
          <Brand className="mx-2 min-h-12 text-base md:mx-2.5 md:min-h-[68px]">
            <Icon name="activity" size={22} />
            工业监控
          </Brand>
          <nav
            aria-label="管理菜单"
            className="flex gap-1.5 [--accent-soft:rgb(56_232_245/0.12)] [--canvas:rgb(255_255_255/0.06)] md:mt-2 md:grid"
          >
            <ButtonLink to="/management/gateways" variant="navigation">
              <Icon name="cpu" size={17} />
              网关管理
            </ButtonLink>
            <ButtonLink to="/management/events" variant="navigation">
              <Icon name="history" size={17} />
              平台事件
            </ButtonLink>
          </nav>
        </div>
      </aside>
      <div className="min-w-0">
        <Navigation />
        <main
          id="management-main"
          className="mx-auto max-w-[1600px] p-[clamp(1.25rem,3vw,2.5rem)]"
          tabIndex={-1}
        >
          {children}
        </main>
      </div>
    </div>
  )
}
