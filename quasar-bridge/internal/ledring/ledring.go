package ledring

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	ledsRoot = "/sys/class/leds"
	ringTrigger = "ledfb-ring"
)

var mu sync.Mutex

// Set drives the ring LED directly through sysfs. Writing brightness detaches
// the kernel ledfb-ring trigger, so callers must eventually call Release.
func Set(color string) {
	var r, g, b byte
	switch color {
	case "white":
		r, g, b = 255, 255, 255
	case "blue":
		r, g, b = 0, 80, 255
	default:
		r, g, b = 0, 0, 0
	}
	mu.Lock()
	defer mu.Unlock()
	for _, trigger := range ringFiles("trigger") {
		_ = os.WriteFile(trigger, []byte("none"), 0644)
	}
	writeBrightness(r, g, b)
}

// Release clears all ring channels and restores the ledfb-ring trigger so maind
// can draw to the ring again.
func Release() {
	mu.Lock()
	defer mu.Unlock()
	writeBrightness(0, 0, 0)
	for _, trigger := range ringFiles("trigger") {
		_ = os.WriteFile(trigger, []byte(ringTrigger), 0644)
	}
}

// Heal restores the trigger at startup if any ring channel lost it.
func Heal() {
	for _, trigger := range ringFiles("trigger") {
		data, err := os.ReadFile(trigger)
		if err != nil {
			continue
		}
		if strings.Contains(string(data), "[none]") {
			Release()
			return
		}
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
