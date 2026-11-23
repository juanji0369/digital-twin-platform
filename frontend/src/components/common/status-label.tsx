import { stateName } from '@/lib/format'

const tones = {
  good: 'text-(--good) bg-[color-mix(in_srgb,var(--good)_12%,var(--paper))]',
  warning:
    'text-(--warning) bg-[color-mix(in_srgb,var(--warning)_12%,var(--paper))]',
  neutral:
    'text-(--neutral) bg-[color-mix(in_srgb,var(--neutral)_12%,var(--paper))]',
}

export function StatusLabel({
  state,
  compact = false,
}: {
  state: string
  compact?: boolean
}) {
  const tone =
    state === 'online' || state === 'ok' || state === 'OK'
      ? 'good'
      : ['unknown', 'UNKNOWN'].includes(state)
        ? 'neutral'
        : 'warning'
  const label =
    state === 'unknown'
      ? '状态未知'
      : state === 'ok'
        ? stateName.OK
        : (stateName[state] ?? state)

  return (
    <span
      className={`inline-flex w-fit items-center gap-1.5 rounded-sm text-xs font-semibold ${tones[tone]} ${compact ? 'bg-transparent! wrap-anywhere' : 'px-2 py-1 whitespace-nowrap'}`}
    >
      <i
        className="size-1.5 shrink-0 rounded-full bg-current"
        aria-hidden="true"
      />
      {label}
    </span>
  )
}
