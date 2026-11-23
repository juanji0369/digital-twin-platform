import { Alert, Button, DataTable, Dialog, ScrollArea } from '@/components/ui'
import type { DialogHandle } from '@/components/ui'
import { useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, messageFor, pathFor } from '@/lib/api'

export function GatewayLogs({
  gateway,
  name,
  close,
}: {
  gateway: string
  name: string
  close: () => void
}) {
  const dialog = useRef<DialogHandle>(null)
  const [notice, setNotice] = useState('')
  const [downloading, setDownloading] = useState(false)
  const path = pathFor(gateway) + '/logs'
  const files = useQuery({
    queryKey: ['gateway', gateway, 'logs'],
    queryFn: ({ signal }) =>
      api<{ list: { fileName: string; size: number }[] }>(path + '/files', {
        signal,
      }),
    retry: false,
  })
  async function download(fileName: string) {
    setNotice('')
    setDownloading(true)
    try {
      const response = await fetch(
        '/api' + path + '?' + new URLSearchParams({ fileName }),
      )
      if (response.status === 404) {
        setNotice('该文件已被清理，日志列表已刷新。')
        await files.refetch()
        return
      }
      if (response.status === 401)
        window.dispatchEvent(new Event('monitoring:expired'))
      if (!response.ok) throw new Error((await response.json()).message)
      const url = URL.createObjectURL(await response.blob())
      const link = document.createElement('a')
      link.href = url
      link.download = fileName
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch (error) {
      setNotice(messageFor(error))
    } finally {
      setDownloading(false)
    }
  }
  return (
    <Dialog
      ref={dialog}
      autoOpen
      size="lg"
      backdrop="soft"
      className="space-y-4 p-5"
      aria-labelledby="gateway-logs-title"
      onClose={close}
    >
      <header>
        <h2 id="gateway-logs-title">网关日志</h2>
        <p className="text-(--muted) text-sm">
          {name}（{gateway}）
        </p>
      </header>
      {files.isPending && <p role="status">正在读取日志文件…</p>}
      {files.error && <Alert>{messageFor(files.error)}</Alert>}
      {files.data &&
        (files.data.list.length ? (
          <ScrollArea role="region" aria-label="日志文件列表" tabIndex={0}>
            <DataTable>
              <thead>
                <tr>
                  <th>文件名</th>
                  <th>大小</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {files.data.list.map((f) => (
                  <tr key={f.fileName}>
                    <td>{f.fileName}</td>
                    <td>{f.size} B</td>
                    <td>
                      <Button
                        disabled={downloading}
                        onClick={() => void download(f.fileName)}
                      >
                        下载
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </DataTable>
          </ScrollArea>
        ) : (
          <p>暂无日志文件</p>
        ))}
      {notice && <p role="status">{notice}</p>}
      <Button onClick={() => dialog.current?.close()}>关闭</Button>
    </Dialog>
  )
}
