package drivers

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"github.com/juanji0369/digital-twin-platform/gateway/internal/collection"
	"github.com/juanji0369/digital-twin-platform/internal/model"
)

var errFrameTooLarge = errors.New("TCP 数据超过配置的帧长上限")

type tcpFrameReader struct {
	source  io.Reader
	pending []byte
	readErr error
	chunk   [16384]byte
}

// 一次只交付一帧，保留同次读取的后续字节。Read 同时返回数据和错误时，先交付完整帧。
func (r *tcpFrameReader) readFrame(f model.Framing) ([]byte, error) {
	delimiter := []byte(f.Delimiter)
	for {
		length, consumed, oversized := frame(r.pending, f, delimiter)
		if oversized {
			return nil, fmt.Errorf("%w：上限 %d 字节", errFrameTooLarge, f.MaxFrameLength)
		}
		if consumed != 0 {
			payload := r.pending[:length]
			r.pending = r.pending[consumed:]
			if len(r.pending) == 0 {
				r.pending = nil
			}
			return payload, nil
		}
		if r.readErr != nil {
			return nil, r.readErr
		}
		var n int
		n, r.readErr = r.source.Read(r.chunk[:])
		r.pending = append(r.pending, r.chunk[:n]...)
	}
}

func frame(data []byte, f model.Framing, delimiter []byte) (length, consume int, oversize bool) {
	if f.Mode == "fixedLength" {
		n := int(f.FrameLength)
		if len(data) < n {
			return 0, 0, false
		}
		return n, n, false
	}
	// 分隔符计入要从缓存移走的长度，采样解码只使用分隔符前的内容。
	if end := bytes.Index(data, delimiter); end >= 0 {
		return end, end + len(delimiter), end > int(f.MaxFrameLength)
	}
	if len(data) <= int(f.MaxFrameLength) {
		return 0, 0, false
	}
	// 帧尾可能是跨两次读取的结束符前缀，只对已经确定的内容计算上限。
	for n := min(len(delimiter)-1, len(data)); n > 0; n-- {
		if bytes.HasSuffix(data, delimiter[:n]) {
			return 0, 0, len(data)-n > int(f.MaxFrameLength)
		}
	}
	return 0, 0, true
}

// 一帧内各功能共享采样时间，每个功能按自己的字节范围、精度和历史开关生成结果。
func tcpFrameResults(points []collection.Point, payload []byte, exchangeCode string) []collection.Result {
	at := model.Now()
	batch := make([]collection.Result, 0, len(points))
	for _, point := range points {
		value, code := 0.0, exchangeCode
		if code == "" {
			value, code = field(point, payload)
		}
		batch = append(batch, point.Result(at, value, code))
	}
	return batch
}
