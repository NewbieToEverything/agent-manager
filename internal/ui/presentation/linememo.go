package presentation

import (
	"strings"
	"sync"
)

// LineMemo keeps lines painted for recent frames, keyed by everything that
// went into painting them. Most rows of a frame are the rows of the frame
// before it, so the next frame finds them here instead of measuring and
// filling them again. It holds two generations: a line read from the old one
// moves to the young one, and when the young one fills, the old one is
// dropped, so a line no frame asks for leaves within two turns. The zero
// value is ready, and safe from several goroutines.
type LineMemo[K comparable] struct {
	// Own returns key with the strings in it copied. A row is a slice of the
	// capture it was cut from, and a memo that kept the slice would keep
	// every capture a kept row came from. Lines are always copied.
	Own func(K) K

	mu         sync.Mutex
	young, old map[K]keptLine[K]
}

// keptLine is a line with the key the memo owns for it, so that moving it
// between generations does not take on the caller's copy of the key.
type keptLine[K comparable] struct {
	key  K
	line string
}

// lineMemoGeneration is a few frames of a tall terminal's distinct rows.
const lineMemoGeneration = 512

func (m *LineMemo[K]) Get(key K) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if kept, ok := m.young[key]; ok {
		return kept.line, true
	}
	kept, ok := m.old[key]
	if ok {
		m.keep(kept)
	}
	return kept.line, ok
}

func (m *LineMemo[K]) Put(key K, line string) {
	if m.Own != nil {
		key = m.Own(key)
	}
	line = strings.Clone(line)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keep(keptLine[K]{key: key, line: line})
}

func (m *LineMemo[K]) keep(kept keptLine[K]) {
	if len(m.young) >= lineMemoGeneration {
		m.old, m.young = m.young, nil
	}
	if m.young == nil {
		m.young = make(map[K]keptLine[K], lineMemoGeneration)
	}
	m.young[kept.key] = kept
}
