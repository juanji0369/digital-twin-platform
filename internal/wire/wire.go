package wire

import (
	pb "github.com/yuzhiyi520/digital-twin-platform/api/monitoring"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
	"github.com/yuzhiyi520/digital-twin-platform/internal/records"
)

func Sample(s model.Sample) *pb.Sample {
	out := &pb.Sample{DeviceId: s.DeviceID, PropertyId: s.PropertyID, Timestamp: s.Timestamp}
	switch {
	case s.Value == nil:
		out.Result = &pb.Sample_Code{Code: s.Code}
	case s.TransformType == "float64":
		out.Result = &pb.Sample_ValueFloat64{ValueFloat64: *s.Value}
	default:
		out.Result = &pb.Sample_Value{Value: float32(*s.Value)}
	}
	return out
}

func SampleModel(s *pb.Sample) model.Sample {
	out := model.Sample{DeviceID: s.GetDeviceId(), PropertyID: s.GetPropertyId(), Timestamp: s.GetTimestamp()}
	switch v := s.GetResult().(type) {
	case *pb.Sample_Code:
		out.Code = v.Code
	case *pb.Sample_Value:
		value := float64(v.Value)
		out.Value = &value
	case *pb.Sample_ValueFloat64:
		out.Value = &v.ValueFloat64
		out.TransformType = "float64"
	}
	return out
}

func Issue(i model.Issue) *pb.ConnectionIssue {
	return &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Status: i.Status}
}
func IssueModel(i *pb.ConnectionIssue) model.Issue {
	return model.Issue{DeviceID: i.GetDeviceId(), CommunicationID: i.GetCommunicationId(), State: model.State{Status: i.GetStatus()}}
}

func Runtime(r model.Runtime) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal,
		Storage: &pb.StorageStatus{LogFile: r.Storage.Log.Status, ConfigDatabase: r.Storage.Config.Status, CollectionDatabase: r.Storage.Collection.Status}}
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
		ConnectionIssues: issues,
		Storage: model.Storage{
			Log: model.State{Status: r.GetStorage().GetLogFile()}, Config: model.State{Status: r.GetStorage().GetConfigDatabase()},
			Collection: model.State{Status: r.GetStorage().GetCollectionDatabase()},
		},
	}
}

func HistoryStatus(r records.RuntimeStatus) *pb.RuntimeStatus {
	out := &pb.RuntimeStatus{DeviceTotal: r.DeviceTotal, ConnectionTotal: r.ConnectionTotal, PropertyTotal: r.PropertyTotal, Storage: &pb.StorageStatus{ConfigDatabase: r.Storage.Config, CollectionDatabase: r.Storage.Collection, LogFile: r.Storage.Log}}
	for _, i := range r.Issues {
		out.ConnectionIssues = append(out.ConnectionIssues, &pb.ConnectionIssue{DeviceId: i.DeviceID, CommunicationId: i.CommunicationID, Status: i.Status})
	}
	return out
}
