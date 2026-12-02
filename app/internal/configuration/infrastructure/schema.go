package infrastructure

const configurationSchema = `CREATE TABLE IF NOT EXISTS gateways (
 id TEXT PRIMARY KEY NOT NULL, name TEXT, token_digest BYTEA, version BIGINT NOT NULL DEFAULT 0 CHECK(version >= 0),
 report_interval BIGINT NOT NULL DEFAULT 1000 CHECK(report_interval > 0));

CREATE TABLE IF NOT EXISTS gateway_drafts (
 gateway_id TEXT PRIMARY KEY NOT NULL REFERENCES gateways(id), config JSONB NOT NULL);
CREATE TABLE IF NOT EXISTS devices (
 id TEXT PRIMARY KEY NOT NULL, gateway_id TEXT NOT NULL REFERENCES gateways(id),
 version BIGINT NOT NULL CHECK(version >= 0), remark TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS devices_version ON devices(gateway_id,version);
CREATE UNIQUE INDEX IF NOT EXISTS devices_gateway_id ON devices(gateway_id,id);
CREATE TABLE IF NOT EXISTS communications (
 gateway_id TEXT NOT NULL, id TEXT NOT NULL, device_id TEXT NOT NULL,
 version BIGINT NOT NULL CHECK(version >= 0), protocol TEXT NOT NULL, config JSONB NOT NULL, UNIQUE(device_id,id), PRIMARY KEY(gateway_id,id), FOREIGN KEY(gateway_id,device_id) REFERENCES devices(gateway_id,id));
CREATE INDEX IF NOT EXISTS communications_version ON communications(device_id,version);
CREATE TABLE IF NOT EXISTS collection_requests(
 device_id TEXT NOT NULL,communication_id TEXT NOT NULL,id TEXT NOT NULL,version BIGINT NOT NULL,sampling_interval BIGINT NOT NULL CHECK(sampling_interval>0),
 config JSONB NOT NULL,
 PRIMARY KEY(device_id,communication_id,id),
 FOREIGN KEY(device_id,communication_id) REFERENCES communications(device_id,id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS collection_requests_version ON collection_requests(device_id,version);
CREATE TABLE IF NOT EXISTS collection_subscriptions(
 device_id TEXT NOT NULL,id TEXT NOT NULL,communication_id TEXT NOT NULL,version BIGINT NOT NULL,remark TEXT,unit TEXT,
 display_scale DOUBLE PRECISION NOT NULL DEFAULT 1 CHECK(display_scale BETWEEN 0 AND 1.7976931348623157e308),
 transform_type TEXT NOT NULL CHECK(transform_type IN ('float32','float64')),
 store_history BOOLEAN NOT NULL DEFAULT TRUE, report_all_samples BOOLEAN NOT NULL DEFAULT FALSE, priority_report BOOLEAN NOT NULL DEFAULT FALSE,
 config JSONB NOT NULL,
 PRIMARY KEY(device_id,id),
 FOREIGN KEY(device_id,communication_id) REFERENCES communications(device_id,id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS collection_subscriptions_version ON collection_subscriptions(device_id,communication_id,version);
CREATE TABLE IF NOT EXISTS request_properties(
 device_id TEXT NOT NULL,id TEXT NOT NULL,communication_id TEXT NOT NULL,request_id TEXT NOT NULL,remark TEXT,unit TEXT,
 display_scale DOUBLE PRECISION NOT NULL DEFAULT 1 CHECK(display_scale BETWEEN 0 AND 1.7976931348623157e308),
 transform_type TEXT NOT NULL CHECK(transform_type IN ('float32','float64')),
 store_history BOOLEAN NOT NULL DEFAULT TRUE, report_all_samples BOOLEAN NOT NULL DEFAULT FALSE, priority_report BOOLEAN NOT NULL DEFAULT FALSE,
 config JSONB NOT NULL,
 PRIMARY KEY(device_id,id),
 FOREIGN KEY(device_id,communication_id,request_id) REFERENCES collection_requests(device_id,communication_id,id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS request_properties_request ON request_properties(device_id,communication_id,request_id);`
