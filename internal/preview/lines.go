package preview

import (
	"bytes"
	"strings"
	"sync"
	"time"
)

// Line is one line of a service's output. Seq counts from 1 per log; T is
// Unix milliseconds.
type Line struct {
	Seq  int64  `json:"seq"`
	T    int64  `json:"t"`
	Text string `json:"text"`
}

const maxPartial = 8 << 10 // a "line" longer than this is cut and emitted

// LineLog is an io.Writer that splits output into lines and keeps the last
// Max of them. A carriage return without a newline overwrites the line, as
// a terminal would (progress bars). It is safe for concurrent use.
type LineLog struct {
	Max     int
	mu      sync.Mutex
	lines   []Line
	last    int64
	partial []byte
	now     func() time.Time
}

func NewLineLog(max int) *LineLog { return &LineLog{Max: max} }

func (l *LineLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rest := p
	for len(rest) > 0 {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			l.partial = append(l.partial, rest...)
			if len(l.partial) > maxPartial {
				l.emitLocked()
			}
			break
		}
		l.partial = append(l.partial, rest[:i]...)
		l.emitLocked()
		rest = rest[i+1:]
	}
	return len(p), nil
}

// Flush emits a pending partial line (call when the process exits).
func (l *LineLog) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.partial) > 0 {
		l.emitLocked()
	}
}

// Println adds a whole line (the factory's own notes in a log).
func (l *LineLog) Println(s string) {
	l.Write([]byte(s + "\n"))
}

func (l *LineLog) emitLocked() {
	s := strings.TrimRight(string(l.partial), "\r")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	l.partial = l.partial[:0]
	now := time.Now
	if l.now != nil {
		now = l.now
	}
	l.last++
	l.lines = append(l.lines, Line{Seq: l.last, T: now().UnixMilli(), Text: s})
	if l.Max > 0 && len(l.lines) > l.Max {
		// Reslicing keeps this amortized O(1): append copies the window
		// only when the backing array fills, and the old one is then freed.
		l.lines = l.lines[len(l.lines)-l.Max:]
	}
}

// Since returns the kept lines after seq, at most max of them (the newest),
// and the seq of the last line written.
func (l *LineLog) Since(seq int64, max int) ([]Line, int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	i := len(l.lines)
	for i > 0 && l.lines[i-1].Seq > seq {
		i--
	}
	out := l.lines[i:]
	if max > 0 && len(out) > max {
		out = out[len(out)-max:]
	}
	return append([]Line{}, out...), l.last // never nil: encodes as [], not null
}

// Last is the seq of the last line written.
func (l *LineLog) Last() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

// String is the kept output as text.
func (l *LineLog) String() string {
	lines, _ := l.Since(0, 0)
	var b strings.Builder
	for _, ln := range lines {
		b.WriteString(ln.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
