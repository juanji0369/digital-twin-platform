import {
  Checkbox,
  FieldGrid,
  FieldLabel,
  Input,
  Label,
  Select,
} from '@/components/ui'
import { protocolName } from '@/lib/format'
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
  targets,
  onChange,
  move,
}: {
  point: Point
  channel: Channel
  targets: Channel[]
  onChange: (p: Point) => void
  move: (index: number) => void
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
            max={3.4028234663852886e38}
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
        {targets.length > 1 && (
          <Label>
            迁移至同设备的通信配置
            <Select
              value=""
              onChange={(e) => {
                if (e.target.value) move(Number(e.target.value))
              }}
            >
              <option value="">选择目标</option>
              {targets.map((item, i) =>
                item === channel ? null : (
                  <option value={i} key={item.id}>
                    {protocolName[item.protocol]} ·{' '}
                    {item.id ?? `新配置 ${i + 1}`}
                  </option>
                ),
              )}
            </Select>
          </Label>
        )}
      </FieldGrid>
      <ProtocolFields
        values={point.config}
        fields={points[channel.protocol]}
        change={(config) => onChange({ ...point, config })}
      />
    </>
  )
}
