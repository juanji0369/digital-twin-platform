package drivers

import (
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuzhiyi520/digital-twin-platform/gateway/internal/collection"
	"github.com/yuzhiyi520/digital-twin-platform/internal/model"
)

func field(p collection.Point, payload []byte) (float64, string) {
	o := p.Options.ByteField
	if o == nil || o.ByteFrom == nil || o.ByteTo == nil || int(*o.ByteTo) > len(payload) {
		return 0, "DECODE_ERROR"
	}
	// 字段范围按左闭右开切片，ByteTo 是末尾之后的位置。文本字段按 UTF-8 解读并解析数值。
	raw := payload[*o.ByteFrom:*o.ByteTo]
	if o.DataType == "text" {
		if !utf8.Valid(raw) {
			return 0, "DECODE_ERROR"
		}
		v, e := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if errors.Is(e, strconv.ErrRange) {
			return 0, "CONVERSION_ERROR"
		}
		if e != nil {
			return 0, "DECODE_ERROR"
		}
		return v, ""
	}
	return decode(raw, o.DataType, o.ByteOrder)
}

func decode(raw []byte, kind, order string) (float64, string) {
	size := model.Size(kind)
	if len(raw) != size || !model.ValidOrder(size, order) {
		return 0, "DECODE_ERROR"
	}
	// 根据字母定义的目标位置重排，再统一按大端读取。
	// 例如字节序 BA 将原始的两个字节调换，把高位字节放回第一个位置。
	var sorted [8]byte
	for i := range size {
		sorted[int(order[i]-'A')] = raw[i]
	}
	// 整数按有符号或无符号解释，浮点数按位还原，得到驱动统一使用的 float64。
	switch kind {
	case "uint16":
		return float64(binary.BigEndian.Uint16(sorted[:])), ""
	case "int16":
		return float64(int16(binary.BigEndian.Uint16(sorted[:]))), ""
	case "uint32":
		return float64(binary.BigEndian.Uint32(sorted[:])), ""
	case "int32":
		return float64(int32(binary.BigEndian.Uint32(sorted[:]))), ""
	case "float32":
		return float64(math.Float32frombits(binary.BigEndian.Uint32(sorted[:]))), ""
	case "uint64":
		return float64(binary.BigEndian.Uint64(sorted[:])), ""
	case "int64":
		return float64(int64(binary.BigEndian.Uint64(sorted[:]))), ""
	case "float64":
		return math.Float64frombits(binary.BigEndian.Uint64(sorted[:])), ""
	}
	return 0, "DECODE_ERROR"
}

func number(raw any) (float64, bool) {
	// 协议库可能返回多种 Go 数值类型。用类型分支识别并转成 float64，其他类型交给调用方处理。
	switch v := raw.(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int8:
		return float64(v), true
	case int16:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint:
		return float64(v), true
	case uint8:
		return float64(v), true
	case uint16:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	}
	return 0, false
}
