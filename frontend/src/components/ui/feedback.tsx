import { createElement } from 'react'
import type { ComponentProps } from 'react'

const alertTones = {
  error: 'border-red-200 bg-red-50 text-red-900',
  info: 'border-blue-200 bg-blue-50 text-blue-950',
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
      className={`rounded-md border px-3 py-2 text-sm ${alertTones[tone]} ${className}`}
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
    className: `grid justify-items-center gap-2 p-8 text-center text-sm text-(--muted) [&>svg]:text-(--accent) [&>h3]:text-(--ink) ${className}`,
  })
}
