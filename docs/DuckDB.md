# DuckDB 归档与清理

网关业务库与中心平台事件库各自将近期记录保存在 DuckDB，按表和时间范围归档为 Parquet。

## 归档标记与任务

各近期记录表均增加 archive_id：VARCHAR，可空，默认 NULL。NULL 表示尚未归入归档任务，该字段仅供内部存储管理。
归档任务保存在各自 DuckDB 的 archive_jobs 表：

| 字段 | 类型与约束 | 用途 |
| --- | --- | --- |
| archive_id | VARCHAR，主键 | 标识一组确定的归档记录 |
| source_table | VARCHAR | 对应近期记录表，限定为所属数据库中的可归档表 |
| file_path | VARCHAR，唯一 | 对应 Parquet 正式文件路径 |
| state | VARCHAR，pending 或 completed | 归档切换是否已提交 |
| min_time、max_time | UBIGINT | 文件中的最早和最晚业务时间，用于选择查询文件及过期回收 |

每个任务只处理 source_table 指定的一张表，查询和清理按目标表选择对应任务及文件，历史表与状态历史表分别归档。

## 执行顺序

1. 在一个 DuckDB 事务中创建 pending 任务，将选中的近期记录标记为该 archive_id。新写入记录保持 NULL。
2. 按 archive_id 导出记录到临时文件，完整落盘后原子更名为正式 Parquet 文件。临时文件与正式文件位于同一文件系统。
3. 在一个 DuckDB 事务中，删除近期表中对应 archive_id 的记录，并将任务状态设为 completed。事务提交后，该文件纳入查询。

归档记录在最终事务提交前保留，过期清理与归档协调，避免提前删除待归档记录。
查询使用同一 DuckDB 读取快照取得近期记录及 completed 文件清单，按清单读取 Parquet。
归档保持原始标识、时间和数值，同一记录在查询中只返回一次。

## 启动续做

存储模块启动后查询 pending 任务。正式文件尚未生成时，按原 archive_id 重新导出；正式文件已经生成时，继续执行删除记录及更新状态的事务。
completed 任务表示归档切换已经提交。任务状态与近期记录删除在同一事务中修改，用于确定是否还需续做。

## 保留与清理

网关采集历史、网关状态变动历史和 App 事件默认保留 7 天，按各表的业务时间清理过期记录。

| 表 | 业务时间字段 | 保留天数配置 | 记录上限配置 | 默认上限 |
| --- | --- | --- | --- | --- |
| 网关 `history` | `collected_at` | `HISTORY_RETENTION_DAYS` | `HISTORY_RECORD_LIMIT` | 1000 万条 |
| 网关 `status_history` | `occurred_at` | `STATUS_RETENTION_DAYS` | `STATUS_RECORD_LIMIT` | 100 万条 |
| App `events` | `occurred_at` | `APP_EVENT_RETENTION_DAYS` | `APP_EVENT_RECORD_LIMIT` | 100 万条 |

记录上限按表计算，合计 DuckDB 中的近期记录和已归档的 Parquet 记录。某张表超过上限时，删除该表业务日期最早一天的全部记录，仍超限则按天继续删除，直到满足上限。

清理覆盖近期记录和已归档文件，并同步更新文件登记信息。查询与清理由同一存储模块协调，文件删除须等待引用该文件的在途查询结束。
