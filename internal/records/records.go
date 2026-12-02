package records

import "encoding/json"

type Event struct {
	ID         string          `json:"eventId"`
	Type       string          `json:"type"`
	GatewayID  *string         `json:"gatewayId"`
	DeviceID   *string         `json:"deviceId"`
	PropertyID *string         `json:"propertyId"`
	OccurredAt uint64          `json:"occurredAt"`
	ReceivedAt uint64          `json:"receivedAt"`
	Details    json.RawMessage `json:"details"`
}
