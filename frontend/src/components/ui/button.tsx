import { createLink } from '@tanstack/react-router'
import type { ComponentProps } from 'react'

const base =
  'inline-flex min-h-10 cursor-pointer items-center gap-2 rounded-md px-3 py-2 text-sm font-medium disabled:opacity-45'

const variants = {
  primary: 'bg-(--accent) text-(--accent-ink) enabled:hover:brightness-90',
  secondary: 'border border-(--line) bg-(--paper) hover:bg-(--canvas)',
  ghost: 'text-(--muted) hover:bg-(--canvas) hover:text-(--ink)',
  danger: 'text-red-800 hover:bg-red-50',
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
  accent: 'text-(--accent) hover:bg-(--canvas)',
  navigation:
    'border-s-3 border-transparent text-(--muted) hover:bg-(--canvas) hover:text-[#ecfff9] data-[status=active]:border-(--accent) data-[status=active]:bg-(--accent-soft) data-[status=active]:text-[#ecfff9]',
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
