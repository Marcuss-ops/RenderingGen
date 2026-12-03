package store

import (
	"fmt"
	"time"
)

// Delete implements Backend for the in-process store.
func (m *Memory) Delete(key string) error {
	if !CanonicalContentAddress(key) {
		return fmt.Errorf("%w: %q", ErrInvalidContentAddress, key)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, key)
	return nil
}

// Touch implements Backend: the in-process store keeps the access time in
// memory, so the retention sweep can tell a reused object from a one-shot one.
func (m *Memory) Touch(key string) error {
	if !CanonicalContentAddress(key) {
		return fmt.Errorf("%w: %q", ErrInvalidContentAddress, key)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	object, ok := m.objects[key]
	if !ok {
		return ErrNotFound
	}
	if time.Since(object.modTime) >= touchInterval {
		object.modTime = time.Now()
		m.objects[key] = object
	}
	return nil
}
