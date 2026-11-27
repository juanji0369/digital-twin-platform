package batch

import "testing"

func TestBufferKeepsBatchesSeparateAndReusesReleasedStorage(t *testing.T) {
	var b Buffer[*int]
	one, two := 1, 2
	b.Append(&one)
	first := b.Swap()
	b.Append(&two)
	if len(first) != 1 || first[0] != &one {
		t.Fatal("新数据覆盖了正在处理的切片")
	}
	b.Release()
	if first[0] != nil {
		t.Fatal("仍然引用已处理的记录")
	}
	second := b.Swap()
	b.Append(&one)
	if second[0] != &two || &b.Pending()[0] != &first[0] {
		t.Fatal("接收侧没有复用已释放的切片")
	}
	b.Release()
}
