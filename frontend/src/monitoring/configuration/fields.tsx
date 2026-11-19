import { FieldLabel } from '@/shared/field-label'
import { protocolName } from '@/monitoring/api'
import type { Channel, Fields, Point } from '@/monitoring/api'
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
    <div className="field-grid">
      {fields
        .filter((f) => visible(f, values))
        .map((f) => {
          const value = display(read(values, f.key))
          const required =
            typeof f.required === 'function' ? f.required(values) : f.required
          return (
            <label key={f.key}>
              <FieldLabel required={required}>{f.label}</FieldLabel>
              {f.choices ? (
                <select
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
                </select>
              ) : (
                <input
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
            </label>
          )
        })}
    </div>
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
    key: 'remark' | 'unit' | 'samplingInterval',
    value: string,
  ) => {
    const next = { ...point }
    // 保存的配置会省略空字段，编辑时沿用相同的表示。
    if (value === '') delete next[key]
    else if (key === 'samplingInterval') next[key] = Number(value)
    else next[key] = value
    onChange(next)
  }

  return (
    <>
      <div className="field-grid">
        <label>
          显示名称
          <input
            value={point.remark ?? ''}
            onChange={(e) => changeOptional('remark', e.target.value)}
          />
        </label>
        <label>
          单位
          <input
            value={point.unit ?? ''}
            onChange={(e) => changeOptional('unit', e.target.value)}
          />
        </label>
        <label>
          输出精度
          <select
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
          </select>
        </label>
        {(channel.protocol === 'MODBUS_TCP' ||
          (channel.protocol === 'OPC_UA' && point.config.mode === 'poll')) && (
          <label>
            <FieldLabel required>轮询采样间隔 (ms)</FieldLabel>
            <input
              type="number"
              min="1"
              required
              value={point.samplingInterval ?? ''}
                onChange={(e) =>
                  changeOptional('samplingInterval', e.target.value)
                }
            />
          </label>
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={point.storeHistory ?? true}
            onChange={(e) =>
              onChange({ ...point, storeHistory: e.target.checked })
            }
          />
          保存采集历史
        </label>
        {targets.length > 1 && (
          <label>
            迁移至同设备的通信配置
            <select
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
            </select>
          </label>
        )}
      </div>
      <ProtocolFields
        values={point.config}
        fields={points[channel.protocol]}
        change={(config) => onChange({ ...point, config })}
      />
    </>
  )
}
