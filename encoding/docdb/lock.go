package docdb

import (
	"context"
	"sync"
)

// contextRWMutex gives waiting writers priority over new readers.
type contextRWMutex struct {
	mu               sync.Mutex
	changed          chan struct{}
	readers, writers int
	locked           bool
}

func (m *contextRWMutex) signal() {
	if m.changed != nil {
		close(m.changed)
	}
	m.changed = make(chan struct{})
}

func (m *contextRWMutex) acquire(ctx context.Context, write bool) error {
	m.mu.Lock()
	if write {
		m.writers++
	}
	for {
		if err := ctx.Err(); err != nil {
			if write {
				m.writers--
				m.signal()
			}
			m.mu.Unlock()
			return err
		}
		if !m.locked && (write && m.readers == 0 || !write && m.writers == 0) {
			if write {
				m.writers--
				m.locked = true
			} else {
				m.readers++
			}
			m.mu.Unlock()
			if err := ctx.Err(); err != nil {
				if write {
					m.Unlock()
				} else {
					m.RUnlock()
				}
				return err
			}
			return nil
		}
		if m.changed == nil {
			m.changed = make(chan struct{})
		}
		changed := m.changed
		m.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		m.mu.Lock()
	}
}
func (m *contextRWMutex) LockContext(ctx context.Context) error  { return m.acquire(ctx, true) }
func (m *contextRWMutex) RLockContext(ctx context.Context) error { return m.acquire(ctx, false) }
func (m *contextRWMutex) Lock()                                  { _ = m.LockContext(context.Background()) }
func (m *contextRWMutex) RLock()                                 { _ = m.RLockContext(context.Background()) }
func (m *contextRWMutex) Unlock()                                { m.mu.Lock(); m.locked = false; m.signal(); m.mu.Unlock() }
func (m *contextRWMutex) RUnlock() {
	m.mu.Lock()
	m.readers--
	if m.readers == 0 {
		m.signal()
	}
	m.mu.Unlock()
}
