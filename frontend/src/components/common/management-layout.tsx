import { Brand, ButtonLink, SkipLink } from '@/components/ui'
import type { ReactNode } from 'react'
import { Navigation } from '@/components/common/navigation'
import { Icon } from '@/components/common/icons'

export function Management({ children }: { children: ReactNode }) {
  return (
    <div className="grid min-h-dvh grid-cols-[212px_minmax(0,1fr)] bg-(--canvas)">
      <SkipLink href="#management-main">跳到主要内容</SkipLink>
      <aside className="bg-(--rail) px-3.5 pb-5 text-[#eef6fe] [--accent:#61dfcc] [--muted:#bfd0df]">
        <Brand className="mx-3 min-h-[70px]">
          <Icon name="activity" size={23} />
          工业监控
        </Brand>
        <nav
          aria-label="管理菜单"
          className="grid gap-1.5 [--accent-soft:#243b4a] [--canvas:#243b4a]"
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
      </aside>
      <div className="min-w-0">
        <Navigation />
        <main
          id="management-main"
          className="mx-auto max-w-[1600px] p-[clamp(1.5rem,3vw,2.625rem)]"
          tabIndex={-1}
        >
          {children}
        </main>
      </div>
    </div>
  )
}
