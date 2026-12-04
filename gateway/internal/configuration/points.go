package configuration

import (
	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

// ParsePoint binds a validated property to its sampling version and reporting policy.
func ParsePoint(deviceID string, comm model.Communication, request string, version uint64, property model.Property) (collection.Point, error) {
	options, err := model.ParsePointOptions(comm.Protocol, property.Config)
	if err != nil {
		return collection.Point{}, err
	}
	return collection.Point{
		Version:          version,
		CommunicationID:  comm.ID,
		RequestID:        request,
		PriorityReport:   property.PriorityReport,
		ReportAllSamples: property.ReportAllSamples,
		DeviceID:         deviceID,
		PropertyID:       property.ID,
		TransformType:    property.TransformType,
		Options:          options,
	}, nil
}
