import type { GatewayListSearch } from '../list-search'
import {
  Alert,
  Button,
  Dialog,
  EmptyState,
  FieldLabel,
  Input,
  Label,
  Panel,
  TabList,
} from '@/components/ui'
import { useForm, useStore } from '@tanstack/react-form'
import { useQuery, useSuspenseQuery } from '@tanstack/react-query'
import { useBlocker } from '@tanstack/react-router'
import { useId, useRef, useState } from 'react'
import type { DialogHandle } from '@/components/ui'
import { messageFor } from '@/lib/api'
import type { DraftView } from '@/types/api'
import { GatewayDetailHeader } from '../gateway-detail-header'
import { draftQuery, publishedQuery, useSaveDraft } from './draft-query'
import { editableConfig } from './protocol'
import { PublishedConfiguration } from './published'
import { ConfigurationStructure } from './structure'

const configTabs = [
  ['published', '已发布'],
  ['draft', '草稿'],
] as const
type ConfigTab = (typeof configTabs)[number][0]

export function GatewayConfigurationPage({
  gateway,
  listSearch,
}: {
  gateway: string
  listSearch: GatewayListSearch
}) {
  const [tab, setTab] = useState<ConfigTab>('published')
  const id = useId()
  const published = useSuspenseQuery(publishedQuery(gateway))
  const draft = useQuery(draftQuery(gateway))

  return (
    <article className="space-y-5">
      <GatewayDetailHeader
        title={published.data.config.name}
        gatewayId={gateway}
        listSearch={listSearch}
        actions={
          <TabList
            id={id}
            label="配置视图"
            tabs={configTabs}
            selected={tab}
            onSelect={setTab}
            variant="segmented"
          />
        }
      />
      <Panel
        role="tabpanel"
        id={`${id}-published-panel`}
        aria-labelledby={`${id}-published-tab`}
        hidden={tab !== 'published'}
        tabIndex={0}
      >
        {published.error && (
          <Alert className="m-4">{messageFor(published.error)}</Alert>
        )}
        <PublishedConfiguration view={published.data} />
      </Panel>
      <div
        role="tabpanel"
        id={`${id}-draft-panel`}
        aria-labelledby={`${id}-draft-tab`}
        hidden={tab !== 'draft'}
        tabIndex={0}
      >
        {draft.isPending && (
          <EmptyState role="status" as="p">
            正在加载草稿…
          </EmptyState>
        )}
        {draft.error && <Alert>{messageFor(draft.error)}</Alert>}
        {draft.data && (
          <DraftEditor key={gateway} gateway={gateway} draft={draft.data} />
        )}
      </div>
    </article>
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
  const discardDialog = useRef<DialogHandle>(null)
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
        // 入库后设备和功能按 ID 排序，清除基于旧数组下标的选中项。
        setRevision((value) => value + 1)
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
        <Alert tone={notice.bad ? 'error' : 'info'}>{notice.text}</Alert>
      )}
      <fieldset disabled={busy} className="min-w-0 space-y-4">
        <Panel className="sticky top-[61px] z-10 flex flex-wrap items-end justify-between gap-4 bg-(--paper)/95 p-4 backdrop-blur-sm">
          <div className="grid min-w-0 max-w-xl flex-1 basis-[min(100%,20rem)] grid-cols-[minmax(0,2fr)_minmax(0,1fr)] gap-3">
            <form.Field name="config.name">
              {(field) => (
                <Label>
                  <FieldLabel required>网关名称</FieldLabel>
                  <Input
                    name="gateway-name"
                    autoComplete="off"
                    maxLength={100}
                    value={field.state.value}
                    onChange={(e) => field.handleChange(e.target.value)}
                  />
                </Label>
              )}
            </form.Field>
            <form.Field name="config.reportInterval">
              {(field) => (
                <Label>
                  <FieldLabel required>普通采集上报间隔 (ms)</FieldLabel>
                  <Input
                    name="report-interval"
                    type="number"
                    min="1"
                    required
                    value={field.state.value || ''}
                    onChange={(event) =>
                      field.handleChange(Number(event.target.value))
                    }
                  />
                </Label>
              )}
            </form.Field>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span
              className={`mr-1 inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${dirty ? 'border-amber-500/30 bg-amber-500/10 text-(--warning)' : 'border-(--line) bg-(--canvas) text-(--muted)'}`}
            >
              {dirty ? '有未保存修改' : `发布版本 ${saved.version}`}
            </span>
            {dirty && (
              <Button
                variant="ghost"
                onClick={() => {
                  form.reset({ config: saved.config })
                  setRevision((value) => value + 1)
                }}
              >
                放弃修改
              </Button>
            )}
            {saved.hasDraft && (
              <Button
                variant="ghost"
                onClick={() => discardDialog.current?.open()}
              >
                撤回草稿
              </Button>
            )}
            <Button disabled={!dirty} onClick={() => void save(false)}>
              保存草稿
            </Button>
            <Button
              variant="primary"
              disabled={!canPublish}
              onClick={() => void save(true)}
            >
              {dirty ? '保存并发布' : '发布'}
            </Button>
          </div>
        </Panel>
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
      <Dialog
        ref={discardDialog}
        aria-labelledby="discard-draft-title"
        backdrop="soft"
        className="space-y-4 p-6"
      >
        <h2 id="discard-draft-title">撤回已保存的草稿？</h2>
        <p>
          将删除已保存的草稿{dirty && '和当前未保存的修改'}
          ，并载入当前发布配置。
        </p>
        <form method="dialog" className="flex justify-end gap-2">
          <Button type="submit" autoFocus>
            取消
          </Button>
          <Button
            type="submit"
            variant="danger"
            onClick={() => void discardDraft()}
          >
            确认撤回
          </Button>
        </form>
      </Dialog>
      {blocker.status === 'blocked' && (
        <Dialog
          autoOpen
          aria-labelledby="leave-title"
          backdrop="soft"
          className="space-y-4 p-6"
          onCancel={(event) => {
            event.preventDefault()
            blocker.reset()
          }}
        >
          <h2 id="leave-title">
            {dirty ? '离开前处理未保存的草稿' : '配置操作进行中'}
          </h2>
          {notice.bad && <Alert>{notice.text}</Alert>}
          <div className="flex flex-wrap justify-end gap-2">
            <Button onClick={blocker.reset}>继续编辑</Button>
            <Button variant="ghost" disabled={busy} onClick={blocker.proceed}>
              {dirty ? '放弃并离开' : '离开'}
            </Button>
            {dirty && (
              <Button
                variant="primary"
                disabled={busy}
                onClick={async () => {
                  if (await save(false)) blocker.proceed()
                }}
              >
                保存草稿并离开
              </Button>
            )}
          </div>
        </Dialog>
      )}
    </section>
  )
}
