package domain

import (
	"crypto/sha256"

	"github.com/yuzhiyi520/digital-twin-platform/app/internal/messaging"
)

type GatewayRegistered struct {
	ID     string
	View   View
	Digest [sha256.Size]byte
}
type TokenRotated struct {
	ID     string
	Digest [sha256.Size]byte
}
type GatewayConfigPublished struct {
	GatewayID string
	Version   uint64
}

// 写库提交后才发布，登记和凭据变更在订阅者完成内存更新后返回给管理端。
type ConfigurationEvents struct {
	Registered     messaging.Topic[GatewayRegistered]
	Rotated        messaging.Topic[TokenRotated]
	Deleted        messaging.Topic[string]
	DisplayChanged messaging.Topic[View]
	Published      messaging.Topic[GatewayConfigPublished]
}
