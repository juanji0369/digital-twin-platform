import { useForm, useStore } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { useBlocker } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { FieldLabel } from '@/shared/field-label'
import { api, pathFor, messageFor } from '@/monitoring/api'
import type { ConfigView, DraftView } from '@/monitoring/api'
import { draftQuery, useSaveDraft } from './draft-query'
import { editableConfig } from './protocol'
import { ConfigurationStructure } from './structure'
import './editor.css'

export function ConfigurationEditor({ gateway }: { gateway: string }) {
  const [tab, setTab] = useState<'published' | 'draft'>('published')
  const published = useQuery({
    queryKey: ['gateway', gateway, 'published'],
    queryFn: ({ signal }) =>
      api<ConfigView>(pathFor(gateway) + '/config', { signal }),
  })
  const draft = useQuery(draftQuery(gateway))
  return (
    <section className="space-y-4">
      <nav className="tabs" aria-label="配置视图">
        <button
          aria-pressed={tab === 'published'}
          onClick={() => setTab('published')}
        >
          已发布配置
        </button>
        <button aria-pressed={tab === 'draft'} onClick={() => setTab('draft')}>
          草稿
        </button>
      </nav>
      <div hidden={tab !== 'published'}>
        {published.error && <p role="alert">{messageFor(published.error)}</p>}
        {published.data && (
          <section className="surface space-y-3 p-4">
            <h2>
              {published.data.config.name} · 版本 {published.data.version}
            </h2>
            <p>上报间隔 {published.data.config.reportInterval} ms</p>
            {published.data.config.devices.map((d) => (
              <details key={d.id}>
                <summary>{d.remark || d.id}</summary>
                <div className="space-y-2 pl-4">
                  {d.communication.map((c) => (
                    <details key={c.id}>
                      <summary>{c.id}</summary>
                      <pre>{JSON.stringify(c.config, null, 2)}</pre>
                      {c.properties.map((p) => (
                        <details key={p.id}>
                          <summary>{p.remark || p.id}</summary>
                          <pre>{JSON.stringify(p, null, 2)}</pre>
                        </details>
                      ))}
                    </details>
                  ))}
                </div>
              </details>
            ))}
            {!published.data.config.devices.length && <p>暂无已发布设备</p>}
          </section>
        )}
      </div>
      <div hidden={tab !== 'draft'}>
        {draft.error && <p role="alert">{messageFor(draft.error)}</p>}
        {draft.data && (
          <DraftEditor key={gateway} gateway={gateway} draft={draft.data} />
        )}
      </div>
    </section>
  )
}

function DraftEditor({
  gateway,
  draft,
}: {
  gateway: string
  draft: DraftView
}) {
  const [saved, setSaved] = useState(() => ({
    ...draft,
    config: editableConfig(draft.config),
  }))
  const [notice, setNotice] = useState({ text: '', bad: false })
  const [revision, setRevision] = useState(0)
  const inFlight = useRef(false)
  const leaveDialog = useRef<HTMLDialogElement>(null)
  const discardDialog = useRef<HTMLDialogElement>(null)
  const { mutateAsync, isPending: busy } = useSaveDraft(gateway)
  // Form 每次渲染都会接收 defaultValues，必须与最近一次成功提交的基线一致。
  const form = useForm({ defaultValues: { config: saved.config } })
  const dirty = useStore(form.store, (state) => !state.isDefaultValue)
  const canPublish = dirty || saved.hasDraft
  const blocker = useBlocker({
    shouldBlockFn: ({ current, next }) =>
      (dirty || inFlight.current) && current.pathname !== next.pathname,
    enableBeforeUnload: dirty || busy,
    withResolver: true,
  })
  useEffect(() => {
    const dialog = leaveDialog.current
    if (blocker.status === 'blocked' && dialog && !dialog.open)
      dialog.showModal()
  }, [blocker.status])

  const resetBaseline = (result: DraftView) => {
    const config = editableConfig(result.config)
    setSaved({ ...result, config })
    form.reset({ config })
  }

  const discardDraft = async () => {
    if (inFlight.current) return
    inFlight.current = true
    setNotice({ text: '', bad: false })
    try {
      resetBaseline(await mutateAsync({ type: 'discard' }))
      setRevision((value) => value + 1)
      setNotice({ text: '草稿已撤回', bad: false })
    } catch (error) {
      setNotice({ text: messageFor(error), bad: true })
    } finally {
      inFlight.current = false
    }
  }

  const save = async (publish: boolean) => {
    if (inFlight.current || !(publish ? canPublish : dirty)) return false
    const config = form.state.values.config
    inFlight.current = true
    setNotice({ text: '', bad: false })
    let draftSaved = false
    try {
      if (dirty) {
        const result = await mutateAsync({
          type: 'save',
          config,
        })
        resetBaseline(result)
        draftSaved = true
      }
      if (publish) {
        const result = await mutateAsync({
          type: 'publish',
        })
        resetBaseline(result)
        setNotice({ text: `已发布 · 版本 ${result.version}`, bad: false })
      } else {
        setNotice({ text: '草稿已保存', bad: false })
      }
      return true
    } catch (error) {
      const detail = messageFor(error)
      setNotice({
        text: draftSaved ? `草稿已保存，发布失败：${detail}` : detail,
        bad: true,
      })
      return false
    } finally {
      inFlight.current = false
    }
  }

  return (
    <section className="space-y-4" data-unsaved={dirty || busy}>
      {notice.text && (
        <p
          role={notice.bad ? 'alert' : 'status'}
          className={`notice ${notice.bad ? 'bad' : ''}`}
        >
          {notice.text}
        </p>
      )}
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <div className="surface flex flex-wrap items-end justify-between gap-4 p-4">
          <form.Field name="config.name">
            {(field) => (
              <label>
                <FieldLabel required>网关名称</FieldLabel>
                <input
                  maxLength={100}
                  value={field.state.value}
                  onChange={(e) => field.handleChange(e.target.value)}
                />
              </label>
            )}
          </form.Field>
          <form.Field name="config.reportInterval">
            {(field) => (
              <label>
                <FieldLabel required>上报间隔 (ms)</FieldLabel>
                <input
                  type="number"
                  min="1"
                  required
                  value={field.state.value || ''}
                  onChange={(event) =>
                    field.handleChange(Number(event.target.value))
                  }
                />
              </label>
            )}
          </form.Field>
          <div className="flex flex-wrap items-center gap-2">
            <span className="muted mr-2 text-sm">
              {dirty ? '有未保存修改' : `发布版本 ${saved.version}`}
            </span>
            {dirty && (
              <button
                className="ghost"
                onClick={() => {
                  form.reset({ config: saved.config })
                  setRevision((value) => value + 1)
                }}
              >
                放弃修改
              </button>
            )}
            {saved.hasDraft && (
              <button
                className="ghost"
                onClick={() => discardDialog.current?.showModal()}
              >
                撤回草稿
              </button>
            )}
            <button
              className="secondary"
              disabled={!dirty}
              onClick={() => void save(false)}
            >
              保存草稿
            </button>
            <button
              className="primary"
              disabled={!canPublish}
              onClick={() => void save(true)}
            >
              {dirty ? '保存并发布' : '发布'}
            </button>
          </div>
        </div>
        <form.Field name="config">
          {(field) => (
            <ConfigurationStructure
              key={revision}
              config={field.state.value}
              apply={field.handleChange}
            />
          )}
        </form.Field>
      </fieldset>
      <dialog
        ref={discardDialog}
        aria-labelledby="discard-draft-title"
        className="surface m-auto w-[min(92vw,30rem)] space-y-4 p-6 backdrop:bg-black/40"
      >
        <h2 id="discard-draft-title">撤回已保存的草稿？</h2>
        <p>
          将删除已保存的草稿{dirty && '和当前未保存的修改'}
          ，并载入当前发布配置。
        </p>
        <form method="dialog" className="flex justify-end gap-2">
          <button className="secondary" autoFocus>
            取消
          </button>
          <button className="danger" onClick={() => void discardDraft()}>
            确认撤回
          </button>
        </form>
      </dialog>
      {blocker.status === 'blocked' && (
        <dialog
          ref={leaveDialog}
          aria-labelledby="leave-title"
          className="surface m-auto w-[min(92vw,30rem)] space-y-4 p-6 backdrop:bg-black/40"
          onCancel={(event) => {
            event.preventDefault()
            blocker.reset()
          }}
        >
          <h2 id="leave-title">
            {dirty ? '离开前处理未保存的草稿' : '配置操作进行中'}
          </h2>
          {notice.bad && (
            <p role="alert" className="notice bad">
              {notice.text}
            </p>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <button className="secondary" onClick={blocker.reset}>
              继续编辑
            </button>
            <button className="ghost" disabled={busy} onClick={blocker.proceed}>
              {dirty ? '放弃并离开' : '离开'}
            </button>
            {dirty && (
              <button
                className="primary"
                disabled={busy}
                onClick={async () => {
                  if (await save(false)) blocker.proceed()
                }}
              >
                保存草稿并离开
              </button>
            )}
          </div>
        </dialog>
      )}
    </section>
  )
}
