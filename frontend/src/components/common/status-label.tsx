import { stateName } from '@/lib/format'

const tones = {
  good: 'text-(--good) bg-[color-mix(in_srgb,var(--good)_12%,var(--paper))] border-[color-mix(in_srgb,var(--good)_25%,transparent)]',
  warning:
    'text-(--warning) bg-[color-mix(in_srgb,var(--warning)_12%,var(--paper))] border-[color-mix(in_srgb,var(--warning)_25%,transparent)]',
  neutral:
    'text-(--neutral) bg-[color-mix(in_srgb,var(--neutral)_12%,var(--paper))] border-[color-mix(in_srgb,var(--neutral)_25%,transparent)]',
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
      className={`inline-flex w-fit items-center gap-1.5 rounded-full text-xs font-semibold ${tones[tone]} ${compact ? 'border-0 bg-transparent! wrap-anywhere' : 'border px-2.5 py-0.5 whitespace-nowrap'}`}
    >
      <i
        className={`size-1.5 shrink-0 rounded-full bg-current ${tone === 'good' && !compact ? 'animate-pulse' : ''}`}
        aria-hidden="true"
      />
      {label}
    </span>
  )
}
