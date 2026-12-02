package gatewayview

// 网关事件与浏览器订阅共用一个先进先出的队列。发布方只负责入队，
// 后台处理样本时不持队列锁，也不占用网关状态锁。
func (h *Hub) enqueue(work func()) {
	h.queueMu.Lock()
	defer h.queueMu.Unlock()
	h.pending = append(h.pending, work)
	if !h.running {
		h.running = true
		go h.dispatch()
	}
}

func (h *Hub) dispatch() {
	for {
		h.queueMu.Lock()
		batch := h.pending
		h.pending = nil
		if len(batch) == 0 {
			h.running = false
			h.queueMu.Unlock()
			return
		}
		h.queueMu.Unlock()
		for _, work := range batch {
			work()
		}
	}
}

// 读取摘要或切换订阅时，先处理在它之前入队的事件。
func (h *Hub) runInOrder(work func()) {
	done := make(chan struct{})
	h.enqueue(func() { work(); close(done) })
	<-done
}
