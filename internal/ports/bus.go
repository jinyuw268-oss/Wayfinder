package ports

import (
	"sync"
	"time"

	"wayfinder/internal/model"
)

// NewBus 返回进程内事件总线。
func NewBus() Bus {
	return &bus{subs: map[int]chan model.Event{}}
}

type bus struct {
	mu   sync.Mutex
	next int
	subs map[int]chan model.Event
}

func (b *bus) Publish(e model.Event) {
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		select {
		case ch <- e:
		default: // 订阅者处理不过来:丢弃这一条,不阻塞发布方
		}
	}
}

func (b *bus) Subscribe(buffer int) (<-chan model.Event, func()) {
	if buffer < 1 {
		buffer = 1
	}
	ch := make(chan model.Event, buffer)
	b.mu.Lock()
	id := b.next
	b.next++
	b.subs[id] = ch
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
			close(ch)
		})
	}
}
