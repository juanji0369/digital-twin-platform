import { createElement } from 'react'
import type { ComponentProps } from 'react'

type PanelTag = 'div' | 'section' | 'form' | 'article'

export function Panel<TTag extends PanelTag = 'div'>({
  as,
  className = '',
  ...props
}: ComponentProps<TTag> & { as?: TTag }) {
  return createElement(as ?? 'div', {
    ...props,
    className: `rounded-xl border border-(--line) bg-(--paper) shadow-(--shadow-panel) ${className}`,
  })
}

type TextTag = 'span' | 'p' | 'div' | 'dd' | 'strong' | 'td'

export function MonoText<TTag extends TextTag = 'span'>({
  as,
  className = '',
  ...props
}: ComponentProps<TTag> & { as?: TTag }) {
  return createElement(as ?? 'span', {
    ...props,
    className: `font-mono tabular-nums ${className}`,
  })
}

export function ScrollArea({
  className = '',
  ...props
}: ComponentProps<'div'>) {
  return (
    <div
      {...props}
      className={`overflow-x-auto rounded-[inherit] ${className}`}
    />
  )
}

export function DataTable({
  className = '',
  ...props
}: ComponentProps<'table'>) {
  return (
    <table
      {...props}
      className={`w-full border-collapse text-left text-sm tabular-nums [&>thead>tr>th]:border-b [&>thead>tr>th]:border-(--line) [&>thead>tr>th]:bg-(--canvas) [&>thead>tr>th]:px-4 [&>thead>tr>th]:py-3 [&>thead>tr>th]:text-xs [&>thead>tr>th]:font-semibold [&>thead>tr>th]:tracking-wide [&>thead>tr>th]:whitespace-nowrap [&>thead>tr>th]:text-(--muted) [&>tbody>tr]:transition-colors [&>tbody>tr]:hover:bg-(--canvas)/60 [&>tbody>tr>td]:border-b [&>tbody>tr>td]:border-(--line) [&>tbody>tr>td]:px-4 [&>tbody>tr>td]:py-3 [&>tbody>tr>td]:align-middle [&>tbody>tr:last-child>td]:border-b-0 ${className}`}
    />
  )
}

export function SkipLink({ className = '', ...props }: ComponentProps<'a'>) {
  return (
    <a
      {...props}
      className={`fixed start-3 top-2 z-50 -translate-y-[calc(100%+1.25rem)] rounded-lg border border-(--line) bg-(--paper) px-3.5 py-2.5 text-sm font-medium text-(--accent) shadow-md focus:translate-y-0 ${className}`}
    />
  )
}

export function Brand({ className = '', ...props }: ComponentProps<'span'>) {
  return (
    <span
      {...props}
      className={`inline-flex items-center gap-2.5 font-semibold tracking-wide whitespace-nowrap [&>svg]:text-(--accent) ${className}`}
    />
  )
}
