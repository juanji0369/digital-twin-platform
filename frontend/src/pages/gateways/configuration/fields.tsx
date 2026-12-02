import {
  Checkbox,
  FieldGrid,
  FieldLabel,
  Input,
  Label,
  Select,
  Textarea,
} from '@/components/ui'
import type { Channel, Fields, Point } from '@/types/api'
import { display, points, read, visible, write } from './protocol'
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
          if (f.key === 'requestHex') {
            return (
              <RequestBytesFields
                key={f.key}
                label={f.label}
                values={values}
                change={change}
              />
            )
          }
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
              ) : f.kind === 'secret' ? (
                <Input
                  required={required}
                  type="password"
                  value={value}
                  autoComplete="new-password"
                  onChange={(e) => {
                    const raw = e.target.value
                    const next = raw === '' ? undefined : raw
                    change(write(values, f.key, next))
                  }}
                />
              ) : (
                <Input
                  required={required}
                  type={f.kind === 'number' ? 'number' : 'text'}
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

function RequestBytesFields({
  label,
  values,
  change,
}: {
  label: string
  values: Fields
  change: (value: Fields) => void
}) {
  const requestText =
    typeof values.requestText === 'string' ? values.requestText : undefined

  return (
    <>
      <Label>
        请求字节输入方式
        <Select
          value={requestText === undefined ? 'hex' : 'utf8'}
          onChange={(e) =>
            change(
              write(
                values,
                'requestText',
                e.target.value === 'utf8' ? '' : undefined,
              ),
            )
          }
        >
          <option value="hex">十六进制</option>
          <option value="utf8">UTF-8 文本</option>
        </Select>
      </Label>
      <Label className="col-span-2">
        <FieldLabel required>{label}</FieldLabel>
        {requestText === undefined ? (
          <Input
            required
            monospace
            spellCheck={false}
            value={display(values.requestHex)}
            onChange={(e) =>
              change(write(values, 'requestHex', e.target.value || undefined))
            }
          />
        ) : (
          <Textarea
            required
            rows={2}
            spellCheck={false}
            value={requestText}
            onChange={(e) =>
              change(write(values, 'requestText', e.target.value))
            }
          />
        )}
      </Label>
    </>
  )
}

export function PointEditor({
  point,
  channel,
  polling,
  onChange,
}: {
  point: Point
  channel: Channel
  polling: boolean
  onChange: (p: Point) => void
}) {
  const changeOptional = (
    key: 'remark' | 'unit' | 'displayScale',
    value: string,
  ) => {
    const next = { ...point }
    // 保存的配置会省略空字段，编辑时沿用相同的表示。
    if (value === '') delete next[key]
    else if (key === 'displayScale') next[key] = Number(value)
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
        {(
          [
            ['priorityReport', '重点上报'],
            ['reportAllSamples', '上报全部样点'],
          ] as const
        ).map(([key, label]) => (
          <label key={key} className="flex items-center gap-2 text-sm">
            <Checkbox
              checked={point[key] ?? false}
              onChange={(e) => onChange({ ...point, [key]: e.target.checked })}
            />
            {label}
          </label>
        ))}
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
        fields={points[channel.protocol].filter(
          (field) => !polling || field.key !== 'publishingInterval',
        )}
        change={(config) => onChange({ ...point, config })}
      />
    </>
  )
}
