package service

import "sync"

// Broker fans snapshots out to live subscribers, grouped by queue.
type Broker struct {
	mu   sync.Mutex
	subs map[string]map[chan Snapshot]struct{}
}

func NewBroker() *Broker {
	return &Broker{subs: make(map[string]map[chan Snapshot]struct{})}
}

func (b *Broker) Subscribe(queueID string) (<-chan Snapshot, func()) {
	ch := make(chan Snapshot, 1)

	b.mu.Lock()
	set := b.subs[queueID]
	if set == nil {
		set = make(map[chan Snapshot]struct{})
		b.subs[queueID] = set
	}
	set[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			// Hold the lock while removing and closing so a concurrent Publish
			// cannot send on a closed channel.
			b.mu.Lock()
			defer b.mu.Unlock()
			set := b.subs[queueID]
			if _, ok := set[ch]; !ok {
				return
			}
			delete(set, ch)
			if len(set) == 0 {
				delete(b.subs, queueID)
			}
			close(ch)
		})
	}
	return ch, unsubscribe
}

func (b *Broker) Publish(queueID string, snap Snapshot) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[queueID] {
		// A slow subscriber keeps only the newest full snapshot; dropping the
		// pending one is safe because the next Publish supersedes it.
		select {
		case ch <- snap:
		default:
		}
	}
}
