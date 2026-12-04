package wire

import (
	pb "github.com/juanji0369/digital-twin-platform/api/gatewayrpc"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

func Issue(i model.Issue) *pb.ConnectionIssue {
	return &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Status: i.Status}
}
func IssueModel(i *pb.ConnectionIssue) model.Issue {
	return model.Issue{DeviceID: i.GetDeviceId(), CommunicationID: i.GetCommunicationId(), State: model.State{Status: i.GetStatus()}}
}

func Runtime(r model.Runtime) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal,
		CollectionDatabase: r.CollectionDatabase}
	for _, i := range r.ConnectionIssues {
		out.ConnectionIssues = append(out.ConnectionIssues, Issue(i))
	}
	return out
}

func RuntimeModel(r *pb.RuntimeStatus) model.Runtime {
	issues := make([]model.Issue, 0, len(r.GetConnectionIssues()))
	for _, item := range r.GetConnectionIssues() {
		issues = append(issues, IssueModel(item))
	}
	return model.Runtime{
		DeviceTotal: r.GetDeviceTotal(), ConnectionTotal: r.GetConnectionTotal(), PropertyTotal: r.GetPropertyTotal(),
		ConnectionIssues:   issues,
		CollectionDatabase: r.GetCollectionDatabase(),
	}
}
