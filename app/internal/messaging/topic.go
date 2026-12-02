// Package messaging 在 App 进程内分发业务事件。订阅在启动期间注册。
package messaging

type Topic[T any] struct {
	subscribers []func(T)
}

func (t *Topic[T]) Subscribe(handle func(T)) {
	t.subscribers = append(t.subscribers, handle)
}

func (t *Topic[T]) Publish(event T) {
	for _, handle := range t.subscribers {
		handle(event)
	}
}
