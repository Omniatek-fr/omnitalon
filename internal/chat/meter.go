package chat

import (
	"math"
	"sync"
	"time"
)

// Meter follows the answer being written, for the screen and to spot a model that is too slow. It is safe for concurrent use.
type Meter struct {
	mu    sync.Mutex
	now   func() time.Time
	phase string // "" | "load" | "read" | "think" | "write"

	open   bool      // the first word has come
	last   time.Time // last sign of the engine
	tokens int       // of the phase: read, or written
	speed  float64   // of the reading; -1 unknown
	unseen int       // tokens that the current reply may hold before the engine says anything
	reply  int       // number of the current reply
	marks  []mark    // the last seconds of writing, all replies together
}

// mark is a stretch of writing.
type mark struct {
	reply  int
	dt     float64 // seconds
	tokens int
}

const (
	recent   = 5.0   // seconds of writing in the speed shown
	shortest = 0.5   // seconds: below, a speed means nothing, and marks are joined
	kept     = 120.0 // seconds of writing kept
)

func NewMeter() *Meter { return &Meter{now: time.Now, speed: -1} }

// Snapshot is what the model is doing now. TPS is -1 when unknown.
type Snapshot struct {
	Phase  string
	TPS    float64
	Tokens int
}

// Phase says what goes on besides the answers, and forgets the speeds seen so far: another model is coming, or none.
func (m *Meter) Phase(phase string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.phase, m.open, m.last, m.tokens, m.speed, m.marks = phase, false, m.now(), 0, -1, nil
}

func (m *Meter) begin(phase string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.phase, m.open, m.last, m.tokens, m.speed, m.unseen = phase, false, m.now(), 0, -1, 0
	m.reply++
}

// hide notes that the current reply comes in one piece of this many tokens at most.
func (m *Meter) hide(tokens int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unseen = tokens
}

// read notes how much of the text was read, and in how long.
func (m *Meter) read(tokens int, seconds float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last = m.now()
	if m.open {
		return
	}
	m.tokens = max(tokens, 0)
	if seconds > 0 {
		m.speed = float64(m.tokens) / seconds
	}
}

// wrote notes that the answer now holds this many tokens.
func (m *Meter) wrote(tokens int, thinking bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	at := m.now()
	m.phase = "write"
	if thinking {
		m.phase = "think"
	}
	if m.open { // the time before the first word belongs to the reading
		m.add(mark{m.reply, at.Sub(m.last).Seconds(), max(tokens-m.tokens, 0)})
	}
	m.open, m.last, m.tokens = true, at, tokens
}

// block notes an answer that came in one piece.
func (m *Meter) block(tokens int, seconds float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if seconds > 0 {
		m.add(mark{m.reply, seconds, tokens})
	}
}

func (m *Meter) add(k mark) {
	if n := len(m.marks); n > 0 && m.marks[n-1].reply == k.reply && m.marks[n-1].dt < shortest {
		m.marks[n-1].dt += k.dt
		m.marks[n-1].tokens += k.tokens
		return
	}
	m.marks = append(m.marks, k)
	total := 0.0
	for i := len(m.marks) - 1; i > 0; i-- {
		if total += m.marks[i].dt; total > kept {
			m.marks = append([]mark(nil), m.marks[i:]...)
			return
		}
	}
}

func (m *Meter) end() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.phase, m.open, m.last, m.tokens, m.speed, m.unseen = "", false, m.now(), 0, -1, 0
}

// gap is the time since the last word of the current answer.
func (m *Meter) gap() float64 {
	if !m.open {
		return 0
	}
	return math.Max(m.now().Sub(m.last).Seconds(), 0)
}

// Now tells what the model is doing.
func (m *Meter) Now() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{Phase: m.phase, TPS: m.speed, Tokens: m.tokens}
	if m.open {
		s.TPS = -1
		seconds, tokens := m.gap(), 0
		for i := len(m.marks) - 1; i >= 0 && m.marks[i].reply == m.reply && seconds < recent; i-- {
			seconds, tokens = seconds+m.marks[i].dt, tokens+m.marks[i].tokens
		}
		if seconds >= shortest {
			s.TPS = float64(tokens) / seconds
		}
	}
	return s
}

// Slow gives the speed of the last seconds of writing, span at least, and whether it is under limit. Loading and reading do
// not count.
func (m *Meter) Slow(limit float64, span time.Duration) (float64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seconds, tokens := m.gap(), 0
	for i := len(m.marks) - 1; i >= 0 && seconds < span.Seconds(); i-- {
		seconds, tokens = seconds+m.marks[i].dt, tokens+m.marks[i].tokens
	}
	if seconds < span.Seconds() {
		return 0, false
	}
	speed := float64(tokens) / seconds
	return speed, speed < limit
}

// Idle is the time since the engine last gave a sign.
func (m *Meter) Idle() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now().Sub(m.last)
}

// Unseen is how many tokens the engine may be writing without a sign: 0 when it shows each one.
func (m *Meter) Unseen() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unseen
}
