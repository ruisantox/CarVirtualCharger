package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/enbility/ship-go/logging"
)

const (
	MaxLogBufferSize  = 200
	MaxSSESubscribers = 16
)

type LogLevel int

const (
	LevelTrace LogLevel = iota
	LevelDebug
	LevelInfo
	LevelWarn
	LevelError
)

func ParseLogLevel(raw string) LogLevel {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "TRACE":
		return LevelTrace
	case "DEBUG":
		return LevelDebug
	case "WARN", "WARNING":
		return LevelWarn
	case "ERROR":
		return LevelError
	default:
		return LevelInfo
	}
}

func (l LogLevel) String() string {
	switch l {
	case LevelTrace:
		return "TRACE"
	case LevelDebug:
		return "DEBUG"
	case LevelInfo:
		return "INFO"
	case LevelWarn:
		return "WARN"
	case LevelError:
		return "ERROR"
	default:
		return "INFO"
	}
}

type LogEntry struct {
	ID        uint64 `json:"id"`
	Timestamp string `json:"timestamp"`
	Level     string `json:"level"`
	Module    string `json:"module"`
	Message   string `json:"message"`
}

type RingLogger struct {
	mu          sync.RWMutex
	capacity    int
	buf         []LogEntry
	head        int
	count       int
	nextID      uint64
	minLevel    LogLevel
	subscribers map[uint64]chan LogEntry
	nextSubID   uint64
	out         io.Writer
}

func NewRingLogger(minLevel LogLevel) *RingLogger {
	return &RingLogger{
		capacity:    MaxLogBufferSize,
		buf:         make([]LogEntry, MaxLogBufferSize),
		minLevel:    minLevel,
		subscribers: make(map[uint64]chan LogEntry),
		out:         os.Stdout,
	}
}

func (l *RingLogger) SetOutput(w io.Writer) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if w == nil {
		l.out = io.Discard
		return
	}
	l.out = w
}

func (l *RingLogger) SetMinLevel(level LogLevel) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.minLevel = level
}

func (l *RingLogger) Log(level LogLevel, module, msg string) {
	msg = strings.TrimRight(msg, "\r\n")
	if msg == "" {
		return
	}

	l.mu.Lock()
	if level < l.minLevel {
		l.mu.Unlock()
		return
	}

	l.nextID++
	now := time.Now().UTC()
	entry := LogEntry{
		ID:        l.nextID,
		Timestamp: now.Format(time.RFC3339Nano),
		Level:     level.String(),
		Module:    module,
		Message:   msg,
	}

	idx := (l.head + l.count) % l.capacity
	if l.count < l.capacity {
		l.count++
	} else {
		l.head = (l.head + 1) % l.capacity
	}
	l.buf[idx] = entry

	subs := make([]chan LogEntry, 0, len(l.subscribers))
	for _, ch := range l.subscribers {
		subs = append(subs, ch)
	}
	out := l.out
	l.mu.Unlock()

	if out != nil {
		_, _ = fmt.Fprintf(out, "%s %-5s [%s] %s\n", now.Format("2006-01-02T15:04:05Z"), entry.Level, entry.Module, entry.Message)
	}

	for _, ch := range subs {
		select {
		case ch <- entry:
		default:
			// Drop for slow consumers to prevent blocking producers
		}
	}
}

func (l *RingLogger) Tracef(module, format string, args ...any) {
	l.Log(LevelTrace, module, fmt.Sprintf(format, args...))
}

func (l *RingLogger) Debugf(module, format string, args ...any) {
	l.Log(LevelDebug, module, fmt.Sprintf(format, args...))
}

func (l *RingLogger) Infof(module, format string, args ...any) {
	l.Log(LevelInfo, module, fmt.Sprintf(format, args...))
}

func (l *RingLogger) Warnf(module, format string, args ...any) {
	l.Log(LevelWarn, module, fmt.Sprintf(format, args...))
}

func (l *RingLogger) Errorf(module, format string, args ...any) {
	l.Log(LevelError, module, fmt.Sprintf(format, args...))
}

func (l *RingLogger) Recent(limit int, levelFilter, moduleFilter string) []LogEntry {
	if limit <= 0 || limit > l.capacity {
		limit = l.capacity
	}

	lvl := strings.ToUpper(strings.TrimSpace(levelFilter))
	if lvl == "ALL" {
		lvl = ""
	}
	mod := strings.ToLower(strings.TrimSpace(moduleFilter))
	if mod == "all" {
		mod = ""
	}

	l.mu.RLock()
	matched := make([]LogEntry, 0, l.count)
	for i := 0; i < l.count; i++ {
		entry := l.buf[(l.head+i)%l.capacity]
		if lvl != "" && entry.Level != lvl {
			continue
		}
		if mod != "" && strings.ToLower(entry.Module) != mod {
			continue
		}
		matched = append(matched, entry)
	}
	l.mu.RUnlock()

	if len(matched) > limit {
		matched = matched[len(matched)-limit:]
	}
	return matched
}

func (l *RingLogger) Subscribe() (<-chan LogEntry, func()) {
	l.mu.Lock()
	if len(l.subscribers) >= MaxSSESubscribers {
		l.mu.Unlock()
		return nil, func() {}
	}
	ch := make(chan LogEntry, 64)
	l.nextSubID++
	subID := l.nextSubID
	l.subscribers[subID] = ch
	l.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.subscribers, subID)
			l.mu.Unlock()
		})
	}
	return ch, cancel
}

// EEBUSLogger adapts RingLogger to github.com/enbility/ship-go/logging.LoggingInterface.
type EEBUSLogger struct {
	ring *RingLogger
}

var _ logging.LoggingInterface = (*EEBUSLogger)(nil)

func NewEEBUSLogger(ring *RingLogger) *EEBUSLogger {
	return &EEBUSLogger{ring: ring}
}

func formatArgs(args ...interface{}) string {
	return strings.TrimRight(fmt.Sprintln(args...), "\r\n")
}

func (e *EEBUSLogger) Trace(args ...interface{}) {
	e.ring.Log(LevelTrace, "eebus", formatArgs(args...))
}

func (e *EEBUSLogger) Tracef(format string, args ...interface{}) {
	e.ring.Log(LevelTrace, "eebus", fmt.Sprintf(format, args...))
}

func (e *EEBUSLogger) Debug(args ...interface{}) {
	e.ring.Log(LevelDebug, "eebus", formatArgs(args...))
}

func (e *EEBUSLogger) Debugf(format string, args ...interface{}) {
	e.ring.Log(LevelDebug, "eebus", fmt.Sprintf(format, args...))
}

func (e *EEBUSLogger) Info(args ...interface{}) {
	e.ring.Log(LevelInfo, "eebus", formatArgs(args...))
}

func (e *EEBUSLogger) Infof(format string, args ...interface{}) {
	e.ring.Log(LevelInfo, "eebus", fmt.Sprintf(format, args...))
}

func (e *EEBUSLogger) Error(args ...interface{}) {
	e.ring.Log(LevelError, "eebus", formatArgs(args...))
}

func (e *EEBUSLogger) Errorf(format string, args ...interface{}) {
	e.ring.Log(LevelError, "eebus", fmt.Sprintf(format, args...))
}
