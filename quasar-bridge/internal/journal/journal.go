// Package journal writes opt-in conversation text, never raw protocol payloads.
package journal

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

type Config struct {
	Enabled      bool   `json:"enabled"`
	Path         string `json:"path"`
	MaxSizeMB    int    `json:"max_size_mb"`
	MaxBackups   int    `json:"max_backups"`
	MaxTextChars int    `json:"max_text_chars"`
}

func DefaultConfig() Config {
	return Config{Path: "runtime/conversations.jsonl", MaxSizeMB: 10, MaxBackups: 3, MaxTextChars: 16000}
}
func (c Config) Validate() error {
	if c.Path == "" || c.MaxSizeMB < 1 || c.MaxSizeMB > 1024 || c.MaxBackups < 0 || c.MaxBackups > 20 || c.MaxTextChars < 1 || c.MaxTextChars > 64000 {
		return errors.New("invalid conversation_log: require path, max_size_mb 1..1024, max_backups 0..20, max_text_chars 1..64000")
	}
	return nil
}

type Event struct {
	Time      time.Time `json:"time"`
	Session   string    `json:"session,omitempty"`
	Request   string    `json:"request,omitempty"`
	Event     string    `json:"event"`
	Kind      string    `json:"kind,omitempty"`
	Route     string    `json:"route,omitempty"`
	Text      string    `json:"text,omitempty"`
	Speech    string    `json:"speech,omitempty"`
	Delivered bool      `json:"delivered"`
	ElapsedMS int64     `json:"elapsed_ms,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
}
type Writer struct {
	mu       sync.Mutex
	config   Config
	file     *os.File
	size     int64
	enabled  atomic.Bool
	failures atomic.Uint64
}

func (w *Writer) Config() Config   { w.mu.Lock(); defer w.mu.Unlock(); return w.config }
func (w *Writer) Enabled() bool    { return w != nil && w.enabled.Load() }
func (w *Writer) Failures() uint64 { return w.failures.Load() }
func (w *Writer) Configure(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if c == w.config && (!c.Enabled || w.file != nil) {
		return nil
	}
	var f *os.File
	var size int64
	if c.Enabled {
		var err error
		f, size, err = openLog(c.Path)
		if err != nil {
			return err
		}
		// Files .1..20 are the writer's bounded backup namespace.
		for i := c.MaxBackups + 1; i <= 20; i++ {
			name := fmt.Sprintf("%s.%d", c.Path, i)
			info, statErr := os.Lstat(name)
			if errors.Is(statErr, os.ErrNotExist) {
				continue
			}
			if statErr != nil || !info.Mode().IsRegular() {
				f.Close()
				return errors.New("cannot prune conversation log backups")
			}
			if err := os.Remove(name); err != nil {
				f.Close()
				return errors.New("cannot prune conversation log backups")
			}
		}
	}
	if w.file != nil {
		w.file.Close()
	}
	w.file = f
	w.size = size
	w.config = c
	w.enabled.Store(c.Enabled)
	return nil
}
func openLog(path string) (*os.File, int64, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, 0, errors.New("cannot create conversation log directory")
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, 0, errors.New("conversation log must be a regular file")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, 0, errors.New("cannot open conversation log")
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, errors.New("cannot stat conversation log")
	}
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return nil, 0, errors.New("cannot protect conversation log")
	}
	return f, info.Size(), nil
}
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.enabled.Store(false)
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}
func shorten(s string, n int) (string, bool) {
	if utf8.RuneCountInString(s) <= n {
		return s, false
	}
	return string([]rune(s)[:n]), true
}
func (w *Writer) Record(e Event) {
	if !w.Enabled() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.enabled.Load() || !w.config.Enabled {
		return
	}
	if w.file == nil {
		var err error
		w.file, w.size, err = openLog(w.config.Path)
		if err != nil {
			w.noteFailure()
			return
		}
	}
	e.Time = time.Now().UTC()
	var a, b bool
	e.Text, a = shorten(e.Text, w.config.MaxTextChars)
	e.Speech, b = shorten(e.Speech, w.config.MaxTextChars)
	e.Truncated = a || b
	raw, err := json.Marshal(e)
	if err == nil {
		raw = append(raw, '\n')
		if w.size+int64(len(raw)) > int64(w.config.MaxSizeMB)<<20 {
			err = w.rotate()
		}
		if err == nil {
			var n int
			n, err = w.file.Write(raw)
			w.size += int64(n)
		}
	}
	if err != nil {
		// No payload or path in operational logs, and no failed logging error reaches the speaker.
		w.noteFailure()
	}
}

// DeleteAll removes the conversation log and all of its backups. The writer
// stays configured and reopens a fresh file on the next event.
func (w *Writer) DeleteAll() (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	removed := 0
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	w.size = 0
	path := w.config.Path
	if path == "" {
		return 0, nil
	}
	count, err := removeLog(path)
	removed += count
	if err != nil {
		return removed, err
	}
	for i := 1; i <= 20; i++ {
		count, err := removeLog(fmt.Sprintf("%s.%d", path, i))
		removed += count
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// DeleteToday removes events whose local date in loc equals today's date.
// Backups rotated on the same day are filtered too.
func (w *Writer) DeleteToday(now time.Time, loc *time.Location) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if loc == nil {
		loc = time.UTC
	}
	year, month, day := now.In(loc).Date()
	path := w.config.Path
	if path == "" {
		return 0, nil
	}
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	removed := 0
	files := []string{path}
	for i := 1; i <= 20; i++ {
		files = append(files, fmt.Sprintf("%s.%d", path, i))
	}
	for index, name := range files {
		count, err := filterLog(name, func(t time.Time) bool {
			y, m, d := t.In(loc).Date()
			return y == year && m == month && d == day
		})
		removed += count
		if err != nil {
			return removed, err
		}
		if index == 0 {
			if info, statErr := os.Lstat(path); statErr == nil && info.Mode().IsRegular() {
				w.file, w.size, _ = openLog(path)
			}
		}
	}
	return removed, nil
}

func removeLog(path string) (int, error) {
	count := 0
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		count = 1
		if err := os.Remove(path); err != nil {
			return 0, errors.New("cannot remove conversation log")
		}
	}
	return count, nil
}

func filterLog(path string, drop func(time.Time) bool) (int, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, nil
	}
	if !info.Mode().IsRegular() {
		return 0, errors.New("conversation log must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, errors.New("cannot read conversation log")
	}
	removed := 0
	kept := make([]byte, 0, len(data))
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var event struct {
			Time time.Time `json:"time"`
		}
		if json.Unmarshal(line, &event) == nil && !event.Time.IsZero() && drop(event.Time) {
			removed++
			continue
		}
		kept = append(kept, line...)
		kept = append(kept, '\n')
	}
	if removed == 0 {
		return 0, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".journal-*")
	if err != nil {
		return 0, errors.New("cannot rewrite conversation log")
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(0600); err == nil {
		_, err = tmp.Write(kept)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return 0, errors.New("cannot rewrite conversation log")
	}
	if err := os.Rename(name, path); err != nil {
		return 0, errors.New("cannot rewrite conversation log")
	}
	return removed, nil
}

func (w *Writer) noteFailure() {
	if w.failures.Add(1) == 1 {
		slog.Warn("conversation_log_write_failed")
	}
}
func (w *Writer) rotate() error {
	if err := w.file.Close(); err != nil {
		return err
	}
	w.file = nil
	c := w.config
	for i := c.MaxBackups; i > 1; i-- {
		src := fmt.Sprintf("%s.%d", c.Path, i-1)
		dst := fmt.Sprintf("%s.%d", c.Path, i)
		if err := os.Rename(src, dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if c.MaxBackups > 0 {
		if err := os.Rename(c.Path, c.Path+".1"); err != nil {
			return err
		}
	} else if err := os.Remove(c.Path); err != nil {
		return err
	}
	f, err := os.OpenFile(c.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	w.file = f
	w.size = 0
	return nil
}
