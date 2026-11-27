// Package batch 提供单消费者使用的双切片缓存。
package batch

// Buffer 的零值可直接使用。生产者在同一把业务锁内追加，消费者在该锁内交换，
// 随后独占取出的切片。处理结束后调用 Release，再开始下一轮交换。
type Buffer[T any] struct {
	receiving  []T
	processing []T
}

func (b *Buffer[T]) Append(item T) { b.receiving = append(b.receiving, item) }

// Pending 只在接收锁内使用，可按位置覆盖本轮已收到的记录。
func (b *Buffer[T]) Pending() []T { return b.receiving }

func (b *Buffer[T]) Swap() []T {
	b.receiving, b.processing = b.processing, b.receiving
	return b.processing
}

// Release 可在接收锁外调用，清除引用并保留切片容量供下轮复用。
func (b *Buffer[T]) Release() {
	clear(b.processing)
	b.processing = b.processing[:0]
}

// DiscardPending 在接收锁内放弃尚未交付的数据，用于停机排空超时。
func (b *Buffer[T]) DiscardPending() { b.receiving = nil }
