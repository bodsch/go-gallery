package logx

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

type Level int

const (
	Debug Level = iota
	Info
	Warn
	Error
)

type Config struct {
	Level      string // debug|info|warn|error
	Format     string // text|json
	TimeLayout string // optional, default RFC3339
	Writer     io.Writer
}

type Logger struct {
	core *core
	kvs  []any
}

type core struct {
	mu         sync.Mutex
	w          io.Writer
	level      Level
	formatJSON bool
	timeLayout string
}

var global = &Logger{core: &core{
	w:          os.Stdout,
	level:      Info,
	formatJSON: false,
	timeLayout: time.RFC3339,
}}

// Init konfiguriert globalen Logger und hookt das Standardlog um.
func Init(cfg Config) {
	c := global.core
	c.mu.Lock()
	defer c.mu.Unlock()

	if cfg.Writer != nil {
		c.w = cfg.Writer
	} else {
		c.w = os.Stdout
	}
	switch strings.ToLower(cfg.Level) {
	case "debug":
		c.level = Debug
	case "info", "":
		c.level = Info
	case "warn", "warning":
		c.level = Warn
	case "error":
		c.level = Error
	default:
		c.level = Info
	}
	c.formatJSON = strings.ToLower(cfg.Format) == "json"
	if cfg.TimeLayout != "" {
		c.timeLayout = cfg.TimeLayout
	}

	// stdlib log auf unseren Writer umbiegen
	log.SetOutput(writerFunc(func(p []byte) (int, error) {
		// stdlog bekommt Level=info
		global.log(Info, strings.TrimRight(string(p), "\n"), nil)
		return len(p), nil
	}))
	log.SetFlags(0)
}

func L() *Logger { return global }

func Module(name string) *Logger { return global.With("mod", name) }

func (l *Logger) With(kv ...any) *Logger {
	cp := make([]any, len(l.kvs), len(l.kvs)+len(kv))
	copy(cp, l.kvs)
	cp = append(cp, kv...)
	return &Logger{core: l.core, kvs: cp}
}

func (l *Logger) Enabled(lv Level) bool { return lv >= l.core.level }

func (l *Logger) Debugf(f string, a ...any) { l.log(Debug, fmt.Sprintf(f, a...), nil) }
func (l *Logger) Infof(f string, a ...any)  { l.log(Info, fmt.Sprintf(f, a...), nil) }
func (l *Logger) Warnf(f string, a ...any)  { l.log(Warn, fmt.Sprintf(f, a...), nil) }
func (l *Logger) Errorf(f string, a ...any) { l.log(Error, fmt.Sprintf(f, a...), nil) }

func Debugf(f string, a ...any) { global.Debugf(f, a...) }
func Infof(f string, a ...any)  { global.Infof(f, a...) }
func Warnf(f string, a ...any)  { global.Warnf(f, a...) }
func Errorf(f string, a ...any) { global.Errorf(f, a...) }

func (l *Logger) log(lv Level, msg string, kv map[string]any) {
	if !l.Enabled(lv) {
		return
	}
	c := l.core
	c.mu.Lock()
	defer c.mu.Unlock()

	ts := time.Now().Format(c.timeLayout)
	levelStr := [...]string{"debug", "info", "warn", "error"}[lv]

	if c.formatJSON {
		m := map[string]any{
			"ts":    ts,
			"level": levelStr,
			"msg":   msg,
		}
		// fields aus Logger.With
		for i := 0; i+1 < len(l.kvs); i += 2 {
			if k, ok := l.kvs[i].(string); ok {
				m[k] = l.kvs[i+1]
			}
		}
		// zusätzliche kv
		for k, v := range kv {
			m[k] = v
		}
		enc := json.NewEncoder(c.w)
		_ = enc.Encode(m)
		return
	}

	// text key=value
	var b strings.Builder
	b.WriteString(ts)
	b.WriteByte(' ')
	b.WriteString(levelStr)
	// fields
	for i := 0; i+1 < len(l.kvs); i += 2 {
		if k, ok := l.kvs[i].(string); ok {
			fmt.Fprintf(&b, " %s=%q", k, l.kvs[i+1])
		}
	}
	// msg ans Ende
	fmt.Fprintf(&b, " msg=%q\n", msg)
	_, _ = c.w.Write([]byte(b.String()))
}

type writerFunc func(p []byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }
