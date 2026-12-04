package api

import (
	"bytes"
	"strings"
	"sync"
)

// LogBuffer captures recent log lines in a bounded ring buffer and fans out
// new lines to live subscribers (such as WebSocket telemetry clients).
type LogBuffer struct {
	mu       sync.Mutex
	capacity int
	lines    []string
	partial  bytes.Buffer
	subs     map[chan string]struct{}
}

// NewLogBuffer creates a bounded log buffer holding at most capacity lines.
func NewLogBuffer(capacity int) *LogBuffer {
	if capacity <= 0 {
		capacity = 250
	}
	return &LogBuffer{
		capacity: capacity,
		lines:    make([]string, 0, capacity),
		subs:     make(map[chan string]struct{}),
	}
}

// Write implements io.Writer, buffering partial writes until a newline arrives.
func (b *LogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	for _, ch := range p {
		if ch == '\n' {
			line := strings.TrimRight(b.partial.String(), "\r")
			b.partial.Reset()
			if line != "" {
				b.appendLocked(line)
			}
		} else {
			_ = b.partial.WriteByte(ch)
		}
	}
	return len(p), nil
}

func (b *LogBuffer) appendLocked(line string) {
	if len(b.lines) >= b.capacity {
		copy(b.lines, b.lines[1:])
		b.lines[len(b.lines)-1] = line
	} else {
		b.lines = append(b.lines, line)
	}
	for ch := range b.subs {
		select {
		case ch <- line:
		default:
		}
	}
}

// Append writes a complete log line directly into the buffer.
func (b *LogBuffer) Append(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	b.mu.Lock()
	b.appendLocked(trimmed)
	b.mu.Unlock()
}

// Recent returns a snapshot copy of buffered log lines in chronological order.
func (b *LogBuffer) Recent() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]string, len(b.lines))
	copy(out, b.lines)
	return out
}

// Subscribe registers a subscriber channel for future log lines and returns an unsubscribe hook.
func (b *LogBuffer) Subscribe() (<-chan string, func()) {
	ch := make(chan string, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, cancel
}
