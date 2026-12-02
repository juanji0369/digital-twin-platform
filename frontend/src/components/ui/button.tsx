import { createLink } from '@tanstack/react-router'
import type { ComponentProps } from 'react'

const base =
  'inline-flex min-h-9.5 cursor-pointer items-center justify-center gap-2 rounded-lg px-3.5 py-2 text-sm font-medium transition-all duration-150 active:scale-[0.985] disabled:pointer-events-none disabled:opacity-45'

const variants = {
  primary:
    'bg-(--accent) text-(--accent-ink) shadow-xs enabled:hover:bg-(--accent-hover)',
  secondary:
    'border border-(--line) bg-(--surface-elevated) text-(--ink) shadow-2xs hover:border-(--input-line) hover:bg-(--canvas)',
  ghost: 'text-(--muted) hover:bg-(--surface-sunken) hover:text-(--ink)',
  danger:
    'text-(--danger) hover:bg-(--danger-soft)',
}

type ButtonVariant = keyof typeof variants

export function Button({
  variant = 'secondary',
  type = 'button',
  className = '',
  ...props
}: ComponentProps<'button'> & { variant?: ButtonVariant }) {
  return (
    <button
      {...props}
      type={type}
      className={`${base} ${variants[variant]} ${className}`}
    />
  )
}

const linkVariants = {
  ...variants,
  accent: 'text-(--accent) hover:bg-(--accent-soft)/65',
  navigation:
    'justify-start border-s-3 border-transparent text-(--muted) hover:bg-white/6 hover:text-[#f0fdfa] data-[status=active]:border-(--accent) data-[status=active]:bg-(--accent-soft) data-[status=active]:text-[#f0fdfa]',
}

function ButtonAnchor({
  variant = 'secondary',
  className = '',
  ...props
}: ComponentProps<'a'> & { variant?: keyof typeof linkVariants }) {
  return (
    <a {...props} className={`${base} ${linkVariants[variant]} ${className}`} />
  )
}

export const ButtonLink = createLink(ButtonAnchor)
