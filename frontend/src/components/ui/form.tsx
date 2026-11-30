import type { ComponentProps, ReactNode } from 'react'

const control =
  'min-h-10 w-full rounded-md border border-(--input-line) bg-(--paper) px-3 py-2 text-sm font-normal'

export function Input({
  monospace,
  className = '',
  ...props
}: ComponentProps<'input'> & { monospace?: boolean }) {
  return (
    <input
      {...props}
      className={`${control} aria-invalid:border-red-700 ${monospace ? 'font-mono tabular-nums' : ''} ${className}`}
    />
  )
}

export function Select({ className = '', ...props }: ComponentProps<'select'>) {
  return <select {...props} className={`${control} ${className}`} />
}

export function Textarea({
  className = '',
  ...props
}: ComponentProps<'textarea'>) {
  return <textarea {...props} className={`${control} ${className}`} />
}

export function Checkbox({
  className = '',
  ...props
}: Omit<ComponentProps<'input'>, 'type'>) {
  return (
    <input
      {...props}
      type="checkbox"
      className={`size-4 shrink-0 accent-(--accent) ${className}`}
    />
  )
}

export function Label({ className = '', ...props }: ComponentProps<'label'>) {
  return (
    <label
      {...props}
      className={`grid min-w-0 gap-1.5 text-sm font-medium ${className}`}
    />
  )
}

export function FieldGrid({ className = '', ...props }: ComponentProps<'div'>) {
  return (
    <div
      {...props}
      className={`grid auto-rows-max grid-cols-2 gap-4 ${className}`}
    />
  )
}

export function SearchField({
  label,
  icon,
  className = '',
  ...props
}: Omit<ComponentProps<'input'>, 'type'> & { label: string; icon: ReactNode }) {
  return (
    <Label
      className={`relative [&>input]:ps-9 [&>svg]:pointer-events-none [&>svg]:absolute [&>svg]:start-3 [&>svg]:top-1/2 [&>svg]:-translate-y-1/2 [&>svg]:text-(--muted) ${className}`}
    >
      <span className="sr-only">{label}</span>
      {icon}
      <Input {...props} type="search" />
    </Label>
  )
}
