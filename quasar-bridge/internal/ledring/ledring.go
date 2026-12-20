package ledring

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ledsRoot     = "/sys/class/leds"
	ringTrigger  = "ledfb-ring"
	leasePath    = "/tmp/led.owner"
	leaseOwner   = "quasar"
	leaseTTL     = 1500 * time.Millisecond
	leaseRefresh = 400 * time.Millisecond
)

var (
	mu         sync.Mutex
	active     bool
	leased     bool
	generation uint64
	hbDone     chan struct{}
)

// Set drives the ring LED directly through sysfs and publishes a short lease
// so Soloist pauses its own visualizer while Quasar Bridge owns the ring.
// Writing brightness detaches the kernel ledfb-ring trigger, so callers must
// eventually call Release.
func Set(color string) {
	r, g, b := colorRGB(color)
	mu.Lock()
	defer mu.Unlock()
	active = true
	leased = true
	writeLease()
	if hbDone == nil {
		generation++
		done := make(chan struct{})
		hbDone = done
		go heartbeat(generation, done)
	}
	for _, trigger := range ringFiles("trigger") {
		_ = os.WriteFile(trigger, []byte("none"), 0644)
	}
	writeBrightness(r, g, b)
}

func heartbeat(gen uint64, done chan struct{}) {
	ticker := time.NewTicker(leaseRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
			mu.Lock()
			if active && leased && gen == generation {
				writeLease()
			}
			mu.Unlock()
		}
	}
}

func writeLease() {
	deadline := time.Now().Add(leaseTTL).UnixMilli()
	data := []byte(leaseOwner + " " + strconv.FormatInt(deadline, 10) + "\n")
	tmp := leasePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return
	}
	if err := os.Rename(tmp, leasePath); err != nil {
		_ = os.Remove(tmp)
	}
}

func ownsLease() bool {
	data, err := os.ReadFile(leasePath)
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data))
	return len(fields) > 0 && fields[0] == leaseOwner
}

// Release clears all ring channels and restores the ledfb-ring trigger so maind
// (and Soloist's own visualizer) can draw to the ring again. Calls made when
// Quasar Bridge does not hold the ring are no-ops and never clobber Soloist.
func Release() {
	mu.Lock()
	defer mu.Unlock()
	if !active && !leased {
		return
	}
	active = false
	if hbDone != nil {
		close(hbDone)
		hbDone = nil
	}
	generation++
	if leased {
		writeBrightness(0, 0, 0)
		for _, trigger := range ringFiles("trigger") {
			_ = os.WriteFile(trigger, []byte(ringTrigger), 0644)
		}
		if ownsLease() {
			_ = os.Remove(leasePath)
		}
		leased = false
	}
}

// Heal restores the trigger at startup if any ring channel lost it. Any lease
// left by a previous process is stale and removed before healing.
func Heal() {
	mu.Lock()
	defer mu.Unlock()
	if active || leased {
		return
	}
	if ownsLease() {
		_ = os.Remove(leasePath)
	}
	for _, trigger := range ringFiles("trigger") {
		data, err := os.ReadFile(trigger)
		if err != nil {
			continue
		}
		if strings.Contains(string(data), "[none]") {
			writeBrightness(0, 0, 0)
			for _, t := range ringFiles("trigger") {
				_ = os.WriteFile(t, []byte(ringTrigger), 0644)
			}
			return
		}
	}
}

func colorRGB(color string) (r, g, b byte) {
	switch color {
	case "white":
		return 255, 255, 255
	case "blue":
		return 0, 80, 255
	default:
		return 0, 0, 0
	}
}

func writeBrightness(r, g, b byte) {
	for _, path := range ringFiles("brightness") {
		name := filepath.Base(filepath.Dir(path))
		var val byte
		switch {
		case strings.Contains(name, ":red:"):
			val = r
		case strings.Contains(name, ":green:"):
			val = g
		case strings.Contains(name, ":blue:"):
			val = b
		default:
			continue
		}
		_ = os.WriteFile(path, []byte(strconv.Itoa(int(val))), 0644)
	}
}

func ringFiles(attr string) []string {
	paths, _ := filepath.Glob(filepath.Join(ledsRoot, "cucumber:*:ring*", attr))
	return paths
}
