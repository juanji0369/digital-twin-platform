import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, messageFor, pathFor } from '@/monitoring/api'

export function GatewayLogs({
  gateway,
  close,
}: {
  gateway: string
  close: () => void
}) {
  const dialog = useRef<HTMLDialogElement>(null)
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
  useEffect(() => {
    dialog.current?.showModal()
  }, [])
  async function download(name: string) {
    setNotice('')
    setDownloading(true)
    try {
      const response = await fetch(
        '/api' + path + '?' + new URLSearchParams({ fileName: name }),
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
      link.download = name
      link.click()
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    } catch (error) {
      setNotice(messageFor(error))
    } finally {
      setDownloading(false)
    }
  }
  return (
    <dialog
      ref={dialog}
      className="surface m-auto w-[min(90vw,40rem)] space-y-4 p-5 backdrop:bg-black/40"
      aria-label="网关日志"
      onCancel={close}
    >
      <h2>网关日志 · {gateway}</h2>
      {files.isPending && <p>正在读取日志文件…</p>}
      {files.error && <p role="alert">{messageFor(files.error)}</p>}
      {files.data &&
        (files.data.list.length ? (
          <table>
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
                    <button
                      className="secondary"
                      disabled={downloading}
                      onClick={() => void download(f.fileName)}
                    >
                      下载
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : (
          <p>暂无日志文件</p>
        ))}
      {notice && <p role="status">{notice}</p>}
      <button className="secondary" onClick={close}>
        关闭
      </button>
    </dialog>
  )
}
