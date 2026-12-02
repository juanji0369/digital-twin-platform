import type { KeyboardEvent } from 'react'

const styles = {
  line: {
    list: 'flex flex-wrap gap-1.5 border-b border-(--line) pb-2.5',
    tab: 'min-h-9.5 cursor-pointer rounded-lg px-3.5 py-2 text-sm font-medium text-(--muted) transition-colors duration-150 hover:bg-(--surface-sunken) hover:text-(--ink) aria-selected:bg-(--accent-soft) aria-selected:text-(--accent)',
  },
  segmented: {
    list: 'inline-flex gap-1 rounded-xl border border-(--line) bg-(--surface-sunken) p-1',
    tab: 'min-h-9 min-w-18 cursor-pointer rounded-lg px-3.5 text-sm font-medium text-(--muted) transition-all duration-150 hover:text-(--ink) aria-selected:bg-(--paper) aria-selected:text-(--accent) aria-selected:shadow-xs',
  },
}

export function TabList<TTab extends string>({
  id,
  label,
  tabs,
  selected,
  onSelect,
  variant = 'line',
}: {
  id: string
  label: string
  tabs: ReadonlyArray<readonly [TTab, string]>
  selected: TTab
  onSelect: (value: TTab) => void
  variant?: keyof typeof styles
}) {
  function moveTab(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const count = tabs.length
    let target: number
    switch (event.key) {
      case 'ArrowLeft':
        target = (index + count - 1) % count
        break
      case 'ArrowRight':
        target = (index + 1) % count
        break
      case 'Home':
        target = 0
        break
      case 'End':
        target = count - 1
        break
      default:
        return
    }
    event.preventDefault()
    const [value] = tabs[target]
    onSelect(value)
    document.getElementById(`${id}-${value}-tab`)?.focus()
  }

  return (
    <div className={styles[variant].list} role="tablist" aria-label={label}>
      {tabs.map(([value, name], index) => (
        <button
          key={value}
          id={`${id}-${value}-tab`}
          type="button"
          role="tab"
          aria-selected={selected === value}
          aria-controls={`${id}-${value}-panel`}
          tabIndex={selected === value ? 0 : -1}
          onClick={() => onSelect(value)}
          onKeyDown={(event) => moveTab(event, index)}
          className={styles[variant].tab}
        >
          {name}
        </button>
      ))}
    </div>
  )
}
