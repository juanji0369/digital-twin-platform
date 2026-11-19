import { useForm, useStore } from '@tanstack/react-form'
import { useQuery } from '@tanstack/react-query'
import { useBlocker } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { FieldLabel } from '@/shared/field-label'
import { ApiError, messageFor } from '@/monitoring/api'
import type { DraftView } from '@/monitoring/api'
import { draftQuery, useSaveDraft } from './draft-query'
import { editableConfig } from './protocol'
import { ConfigurationStructure } from './structure'
import './editor.css'

export function ConfigurationEditor({ gateway }: { gateway: string }) {
  const { data: draft, error } = useQuery(draftQuery(gateway))
  if (!draft && error)
    return (
      <p role="alert" className="notice bad">
        {messageFor(error)}
      </p>
    )
  if (!draft)
    return (
      <p className="muted" role="status">
        正在加载配置…
      </p>
    )
  return <DraftEditor key={gateway} gateway={gateway} draft={draft} />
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
  const [conflict, setConflict] = useState(false)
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

  const resolveConflict = async (keepLocal: boolean) => {
    if (inFlight.current) return
    inFlight.current = true
    const local = form.state.values.config
    try {
      resetBaseline(await mutateAsync({ type: 'reload' }))
      if (keepLocal) form.setFieldValue('config', local)
      setRevision((value) => value + 1)
      setConflict(false)
      setNotice({
        text: keepLocal ? '已保留本地内容，请核对后保存。' : '已载入最新配置',
        bad: false,
      })
    } catch (error) {
      setNotice({ text: messageFor(error), bad: true })
    } finally {
      inFlight.current = false
    }
  }

  const discardDraft = async () => {
    if (inFlight.current || conflict) return
    inFlight.current = true
    setNotice({ text: '', bad: false })
    try {
      resetBaseline(
        await mutateAsync({ type: 'discard', revision: saved.revision }),
      )
      setRevision((value) => value + 1)
      setNotice({ text: '草稿已撤回', bad: false })
    } catch (error) {
      setConflict(error instanceof ApiError && error.code === 409)
      setNotice({ text: messageFor(error), bad: true })
    } finally {
      inFlight.current = false
    }
  }

  const save = async (publish: boolean) => {
    if (inFlight.current || conflict || !(publish ? canPublish : dirty))
      return false
    const config = form.state.values.config
    if (!Number.isInteger(config.reportInterval) || config.reportInterval < 1) {
      setNotice({ text: '上报间隔必须是正整数。', bad: true })
      return false
    }
    const deviceWithoutConnection = publish
      ? config.devices.find((device) => !device.communication.length)
      : undefined
    if (deviceWithoutConnection) {
      const name = deviceWithoutConnection.remark || deviceWithoutConnection.id
      setNotice({
        text: `设备「${name}」至少需要一个通信配置。`,
        bad: true,
      })
      return false
    }
    if (
      publish &&
      config.devices.some((device) =>
        device.communication.some(
          (channel) =>
            !channel.properties.length ||
            channel.properties.some(
              (point) =>
                (channel.protocol === 'MODBUS_TCP' ||
                  (channel.protocol === 'OPC_UA' &&
                    point.config.mode === 'poll')) &&
                !point.samplingInterval,
            ),
        ),
      )
    ) {
      setNotice({
        text: '每个通信配置至少需要一个功能，轮询功能需要正数采样间隔。',
        bad: true,
      })
      return false
    }
    inFlight.current = true
    setNotice({ text: '', bad: false })
    let draftSaved = false
    let expected = saved.revision
    try {
      if (dirty) {
        const result = await mutateAsync({
          type: 'save',
          config,
          revision: expected,
        })
        resetBaseline(result)
        expected = result.revision
        draftSaved = true
      }
      if (publish) {
        const result = await mutateAsync({
          type: 'publish',
          revision: expected,
        })
        resetBaseline(result)
        setNotice({ text: `已发布 · 版本 ${result.version}`, bad: false })
      } else {
        setNotice({ text: '草稿已保存', bad: false })
      }
      return true
    } catch (error) {
      setConflict(error instanceof ApiError && error.code === 409)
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
      {conflict && (
        <div className="surface space-y-2 p-4">
          <p className="text-sm">
            载入最新配置会替换当前内容。保留本地内容后，可以核对并重新保存。
          </p>
          <div className="flex flex-wrap gap-2">
            <button
              className="secondary"
              disabled={busy}
              onClick={() => void resolveConflict(false)}
            >
              载入最新配置
            </button>
            <button
              className="secondary"
              disabled={busy}
              onClick={() => void resolveConflict(true)}
            >
              保留我的内容
            </button>
          </div>
        </div>
      )}
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <div className="surface flex flex-wrap items-end justify-between gap-4 p-4">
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
                disabled={conflict}
                onClick={() => discardDialog.current?.showModal()}
              >
                撤回草稿
              </button>
            )}
            <button
              className="secondary"
              disabled={!dirty || conflict}
              onClick={() => void save(false)}
            >
              保存草稿
            </button>
            <button
              className="primary"
              disabled={!canPublish || conflict}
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
                disabled={busy || conflict}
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
