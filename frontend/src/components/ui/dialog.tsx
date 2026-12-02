import { useEffect, useImperativeHandle, useRef } from 'react'
import type { ComponentPropsWithoutRef, Ref } from 'react'

export interface DialogHandle {
  open: () => void
  close: (returnValue?: string) => void
}

const widths = {
  sm: 'w-[min(92vw,30rem)]',
  md: 'w-[min(92vw,32rem)]',
  lg: 'w-[min(90vw,40rem)]',
  xl: 'w-[min(90vw,52rem)]',
  wide: 'w-[min(calc(100vw-2rem),60rem)]',
}

type DialogProps = Omit<ComponentPropsWithoutRef<'dialog'>, 'open'> & {
  ref?: Ref<DialogHandle>
  autoOpen?: boolean
  size?: keyof typeof widths
  backdrop?: 'dim' | 'soft'
}

function openModal(dialog: HTMLDialogElement | null) {
  if (dialog && !dialog.open) dialog.showModal()
}

export function Dialog({
  ref,
  autoOpen,
  size = 'sm',
  backdrop = 'dim',
  className = '',
  ...props
}: DialogProps) {
  const element = useRef<HTMLDialogElement>(null)

  useImperativeHandle(
    ref,
    () => ({
      open: () => openModal(element.current),
      close: (returnValue) => element.current?.close(returnValue),
    }),
    [],
  )

  useEffect(() => {
    if (autoOpen) openModal(element.current)
  }, [autoOpen])

  return (
    <dialog
      {...props}
      ref={element}
      className={`m-auto max-h-[calc(100dvh-2rem)] overscroll-contain rounded-xl border border-(--line) bg-(--paper) text-(--ink) shadow-(--shadow-floating) wrap-anywhere ${widths[size]} ${backdrop === 'soft' ? 'backdrop:bg-slate-950/45 backdrop:backdrop-blur-[2px]' : 'backdrop:bg-slate-950/75 backdrop:backdrop-blur-xs'} ${className}`}
    />
  )
}
