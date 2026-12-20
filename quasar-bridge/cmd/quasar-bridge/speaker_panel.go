package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// speakerPanel exposes read-only Soloist state and a fixed whitelist of
// playback actions. It never accepts free-form commands or arguments.
type speakerPanel struct {
	StatePath   string
	HistoryPath string
	ControlPath string
	ModePath    string
	Network     func() bool
}

type speakerState struct {
	Mode       string `json:"mode,omitempty"`
	Playback   string `json:"playback,omitempty"`
	Track      string `json:"track,omitempty"`
	Artist     string `json:"artist,omitempty"`
	URI        string `json:"uri,omitempty"`
	Volume     int    `json:"volume,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Updated    string `json:"updated,omitempty"`
}

func (p *speakerPanel) register(mux *http.ServeMux, register func(string, http.HandlerFunc)) {
	if p == nil {
		return
	}
	register("GET /diagnostics/api/speaker", func(w http.ResponseWriter, r *http.Request) {
		state, ok := p.readState()
		history, _ := p.readHistory()
		writeDiagnosticJSON(w, http.StatusOK, map[string]any{
			"available": ok,
			"state":     state,
			"history":   history,
			"mutable":   p.Network == nil || !p.Network(),
		})
	})
	register("POST /diagnostics/api/speaker/action", func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Action string `json:"action"`
		}
		if !readDiagnosticJSON(w, r, &request) {
			return
		}
		if p.Network != nil && p.Network() {
			writeDiagnosticError(w, http.StatusForbidden, "Speaker control is disabled while panel network access is enabled")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		message, err := p.action(ctx, request.Action)
		if err != nil {
			writeDiagnosticError(w, http.StatusConflict, err.Error())
			return
		}
		state, ok := p.readState()
		writeDiagnosticJSON(w, http.StatusOK, map[string]any{"message": message, "available": ok, "state": state})
	})
}

func (p *speakerPanel) readState() (speakerState, bool) {
	var state speakerState
	data, err := os.ReadFile(p.StatePath)
	if err != nil {
		return state, false
	}
	if json.Unmarshal(data, &state) != nil {
		return state, false
	}
	return state, true
}

func (p *speakerPanel) readHistory() ([]speakerState, error) {
	var history []speakerState
	data, err := os.ReadFile(p.HistoryPath)
	if err != nil {
		return []speakerState{}, nil
	}
	if json.Unmarshal(data, &history) != nil {
		return []speakerState{}, nil
	}
	if history == nil {
		history = []speakerState{}
	}
	return history, nil
}

func (p *speakerPanel) action(ctx context.Context, action string) (string, error) {
	switch action {
	case "play", "pause", "next", "prev":
		if err := p.runControl(ctx, action); err != nil {
			return "", errors.New("Soloist control failed")
		}
		return "Команда отправлена.", nil
	case "volume_up", "volume_down":
		state, _ := p.readState()
		step := 5
		volume := state.Volume
		if !strings.EqualFold(state.Playback, "") && volume == 0 {
			volume = 50
		}
		if action == "volume_up" {
			volume += step
		} else {
			volume -= step
		}
		if volume < 0 {
			volume = 0
		}
		if volume > 100 {
			volume = 100
		}
		if err := p.runControl(ctx, "volume", strconv.Itoa(volume)); err != nil {
			return "", errors.New("Soloist volume control failed")
		}
		return "Громкость изменена.", nil
	case "mode_spotify", "mode_yandex", "mode_remote":
		mode := strings.TrimPrefix(action, "mode_")
		if err := p.writeMode(mode); err != nil {
			return "", errors.New("Cannot change Soloist mode")
		}
		return "Режим изменён.", nil
	default:
		return "", errors.New("Unknown speaker action")
	}
}

func (p *speakerPanel) runControl(ctx context.Context, args ...string) error {
	if p.ControlPath == "" {
		return errors.New("control script is not configured")
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{p.ControlPath}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

func (p *speakerPanel) writeMode(mode string) error {
	if p.ModePath == "" {
		return errors.New("mode path is not configured")
	}
	data := []byte(mode + "\n")
	tmp := p.ModePath + ".panel.tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p.ModePath)
}
