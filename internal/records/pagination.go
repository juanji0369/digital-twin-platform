package records

import (
	"errors"
)

type Filter struct {
	From       uint64
	To         uint64
	Device     string
	Properties []string
	Gateway    string
	Type       string
	Size       uint32
	Page       uint32
}

var ErrFilter = errors.New("时间范围或分页非法")

type Page[T any] struct {
	Data  []T    `json:"list"`
	Page  uint32 `json:"page"`
	Size  uint32 `json:"pageSize"`
	Total uint64 `json:"total"`
}
