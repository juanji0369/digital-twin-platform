import { createElement } from 'react'
import type { ComponentProps } from 'react'

const alertTones = {
  error:
    'border-[color-mix(in_srgb,var(--danger)_28%,transparent)] bg-(--danger-soft) text-(--danger)',
  info:
    'border-[color-mix(in_srgb,var(--info)_28%,transparent)] bg-(--info-soft) text-(--info)',
}

export function Alert({
  tone = 'error',
  className = '',
  ...props
}: ComponentProps<'p'> & { tone?: keyof typeof alertTones }) {
  return (
    <p
      role={tone === 'error' ? 'alert' : 'status'}
      {...props}
      className={`rounded-lg border px-3.5 py-2.5 text-sm leading-relaxed ${alertTones[tone]} ${className}`}
    />
  )
}

export function EmptyState<TTag extends 'div' | 'p' = 'div'>({
  as,
  className = '',
  ...props
}: ComponentProps<TTag> & { as?: TTag }) {
  return createElement(as ?? 'div', {
    ...props,
    className: `grid justify-items-center gap-2.5 px-6 py-10 text-center text-sm text-(--muted) [&>svg]:text-(--accent) [&>h3]:text-base [&>h3]:font-semibold [&>h3]:text-(--ink) ${className}`,
  })
}
