import {
  Button,
  Checkbox,
  FieldGrid,
  FieldLabel,
  Input,
  Label,
  Select,
} from '@/components/ui'
import type { Channel, Fields, Point } from '@/types/api'
import {
  display,
  points,
  read,
  tcpRequests,
  newTCPRequest,
  tcpRequestFields,
  visible,
  write,
} from './protocol'
import type { Field } from './protocol'

export function ProtocolFields({
  values,
  fields,
  change,
}: {
  values: Fields
  fields: Field[]
  change: (value: Fields) => void
}) {
  return (
    <FieldGrid>
      {fields
        .filter((f) => visible(f, values))
        .map((f) => {
          const value = display(read(values, f.key))
          const required =
            typeof f.required === 'function' ? f.required(values) : f.required
          return (
            <Label key={f.key}>
              <FieldLabel required={required}>{f.label}</FieldLabel>
              {f.choices ? (
                <Select
                  required={required}
                  value={value}
                  onChange={(e) =>
                    change(write(values, f.key, e.target.value || undefined))
                  }
                >
                  <option value="">请选择</option>
                  {f.choices.map((v) => (
                    <option key={v}>{v}</option>
                  ))}
                </Select>
              ) : (
                <Input
                  required={required}
                  type={
                    f.kind === 'number'
                      ? 'number'
                      : f.kind === 'secret'
                        ? 'password'
                        : 'text'
                  }
                  step={f.kind === 'number' ? 'any' : undefined}
                  value={value}
                  onChange={(e) => {
                    const raw = e.target.value
                    const next =
                      raw === ''
                        ? undefined
                        : f.kind === 'number'
                          ? Number(raw)
                          : f.key === 'framing.delimiter'
                            ? raw
                                .replaceAll('\\n', '\n')
                                .replaceAll('\\r', '\r')
                                .replaceAll('\\t', '\t')
                            : raw
                    change(write(values, f.key, next))
                  }}
                />
              )}
            </Label>
          )
        })}
    </FieldGrid>
  )
}

export function PointEditor({
  point,
  channel,
  onChange,
}: {
  point: Point
  channel: Channel
  onChange: (p: Point) => void
}) {
  const changeOptional = (
    key: 'remark' | 'unit' | 'displayScale' | 'samplingInterval',
    value: string,
  ) => {
    const next = { ...point }
    // 保存的配置会省略空字段，编辑时沿用相同的表示。
    if (value === '') delete next[key]
    else if (key === 'samplingInterval' || key === 'displayScale')
      next[key] = Number(value)
    else next[key] = value
    onChange(next)
  }

  return (
    <>
      <FieldGrid>
        <Label>
          显示名称
          <Input
            value={point.remark ?? ''}
            onChange={(e) => changeOptional('remark', e.target.value)}
          />
        </Label>
        <Label>
          单位
          <Input
            value={point.unit ?? ''}
            onChange={(e) => changeOptional('unit', e.target.value)}
          />
        </Label>
        <Label>
          展示乘数
          <Input
            type="number"
            min={0}
            max={Number.MAX_VALUE}
            step="any"
            placeholder="1"
            value={point.displayScale ?? ''}
            onChange={(e) => changeOptional('displayScale', e.target.value)}
          />
        </Label>
        <Label>
          输出精度
          <Select
            value={point.transformType ?? 'float32'}
            onChange={(e) =>
              onChange({
                ...point,
                transformType: e.target.value as Point['transformType'],
              })
            }
          >
            <option>float32</option>
            <option>float64</option>
          </Select>
        </Label>
        {(channel.protocol === 'MODBUS_TCP' ||
          (channel.protocol === 'OPC_UA' && point.config.mode === 'poll')) && (
          <Label>
            <FieldLabel required>轮询采样间隔 (ms)</FieldLabel>
            <Input
              type="number"
              min="1"
              required
              value={point.samplingInterval ?? ''}
              onChange={(e) =>
                changeOptional('samplingInterval', e.target.value)
              }
            />
          </Label>
        )}
        <label className="flex items-center gap-2 text-sm">
          <Checkbox
            checked={point.storeHistory ?? true}
            onChange={(e) =>
              onChange({ ...point, storeHistory: e.target.checked })
            }
          />
          保存采集历史
        </label>
      </FieldGrid>
      <ProtocolFields
        values={point.config}
        fields={points[channel.protocol].map((field) =>
          field.key === 'requestId'
            ? {
                ...field,
                choices: tcpRequests(channel.config).map(
                  (request) => request.id,
                ),
              }
            : field,
        )}
        change={(config) => onChange({ ...point, config })}
      />
    </>
  )
}

export function TCPRequestEditor({
  channel,
  onChange,
}: {
  channel: Channel
  onChange: (channel: Channel) => void
}) {
  const requests = tcpRequests(channel.config)
  const update = (next: Fields[], properties = channel.properties) =>
    onChange({
      ...channel,
      properties,
      config: { ...channel.config, requests: next },
    })

  function addRequest() {
    let n = requests.length + 1
    while (requests.some((item) => item.id === `req-${n}`)) n++
    update([...requests, newTCPRequest(`req-${n}`)])
  }

  function removeRequest(id: string) {
    // 保留功能及其解析参数，让用户重新选择请求，避免复用同名请求时自动关联旧功能。
    update(
      requests.filter((item) => item.id !== id),
      channel.properties.map((point) =>
        point.config.requestId === id
          ? { ...point, config: write(point.config, 'requestId', undefined) }
          : point,
      ),
    )
  }

  return (
    <section className="space-y-3">
      <h3 className="font-semibold">采集请求</h3>
      {requests.map((request) => (
        <fieldset
          className="space-y-2 rounded border border-(--line) p-3"
          key={request.id}
        >
          <legend>{request.id}</legend>
          <ProtocolFields
            values={request}
            fields={tcpRequestFields}
            change={(value) =>
              update(
                requests.map((item) => (item.id === request.id ? value : item)),
              )
            }
          />
          <Button variant="danger" onClick={() => removeRequest(request.id)}>
            删除请求
          </Button>
        </fieldset>
      ))}
      <Button onClick={addRequest}>添加请求</Button>
    </section>
  )
}
