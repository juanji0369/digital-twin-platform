package records

import (
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

type ConnectionIssue struct {
	DeviceID        string `json:"deviceId"`
	CommunicationID string `json:"communicationId"`
	Status          string `json:"status"`
}
type RuntimeStatus struct {
	DeviceTotal        uint32            `json:"deviceTotal"`
	ConnectionTotal    uint32            `json:"connectionTotal"`
	PropertyTotal      uint32            `json:"propertyTotal"`
	Issues             []ConnectionIssue `json:"connectionIssues"`
	CollectionDatabase string            `json:"collectionDatabase"`
}
type StatusRecord struct {
	GatewayID string        `json:"gatewayId"`
	Timestamp uint64        `json:"timestamp"`
	Version   uint64        `json:"version"`
	Status    RuntimeStatus `json:"status"`
}

func SnapshotRecord(gateway string, s model.Snapshot) StatusRecord {
	issues := make([]ConnectionIssue, 0, len(s.Status.ConnectionIssues))
	for _, i := range s.Status.ConnectionIssues {
		issues = append(issues, ConnectionIssue{i.DeviceID, i.CommunicationID, i.Status})
	}
	return StatusRecord{GatewayID: gateway, Timestamp: s.Timestamp, Version: s.Version, Status: RuntimeStatus{DeviceTotal: s.Status.DeviceTotal, ConnectionTotal: s.Status.ConnectionTotal, PropertyTotal: s.Status.PropertyTotal, Issues: issues, CollectionDatabase: s.Status.CollectionDatabase}}
}
