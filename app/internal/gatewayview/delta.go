package gatewayview

// StateChange 的前后值沿用对象自身的状态或错误码；时间取触发变化的上报时间。
type StateChange struct {
	Object    string
	DeviceID  string
	ID        string
	Before    string
	After     string
	Timestamp uint64
}

type StateDelta struct {
	GatewayID               string
	Normal, Unknown, Issues []StateChange
}

func (d *StateDelta) add(object, device, id, before, after string, at uint64) {
	if before == after {
		return
	}
	change := StateChange{object, device, id, before, after, at}
	switch after {
	case "ok", "online":
		d.Normal = append(d.Normal, change)
	case "unknown":
		d.Unknown = append(d.Unknown, change)
	default:
		d.Issues = append(d.Issues, change)
	}
}

func (g *Gateway) publishDelta(d StateDelta) {
	if g.onDelta != nil && len(d.Normal)+len(d.Unknown)+len(d.Issues) > 0 {
		d.GatewayID = g.id
		g.onDelta(d)
	}
}
