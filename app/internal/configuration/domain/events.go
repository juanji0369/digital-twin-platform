package domain

import (
	"crypto/sha256"

	"github.com/juanji0369/digital-twin-platform/app/internal/messaging"
	"github.com/juanji0369/digital-twin-platform/internal/model"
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
	VersionAdvanced bool
	GatewayID       string
	Version         uint64
	Config          model.Configuration
}

// 写库提交后才发布，登记和凭据变更在订阅者完成内存更新后返回给管理端。
type ConfigurationEvents struct {
	Registered messaging.Topic[GatewayRegistered]
	Rotated    messaging.Topic[TokenRotated]
	Deleted    messaging.Topic[string]
	Published  messaging.Topic[GatewayConfigPublished]
}
