package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"time"

	"quasarbridge/internal/journal"
)

// privacyControl handles exact voice commands for the conversation journal.
type privacyControl struct {
	Configuration *configurationControl
	Logs          *journal.Writer
}

func (p *privacyControl) Handle(ctx context.Context, action string) (string, error) {
	if p == nil || p.Configuration == nil || p.Logs == nil {
		return "", errors.New("privacy control is unavailable")
	}
	switch action {
	case "on", "off":
		enabled := action == "on"
		p.Configuration.mu.Lock()
		current := p.Configuration.active.ConversationLog.Enabled
		p.Configuration.mu.Unlock()
		if current == enabled {
			if enabled {
				return "Запись диалогов уже включена.", nil
			}
			return "Запись диалогов уже выключена.", nil
		}
		value := jsontext.Value("false")
		if enabled {
			value = jsontext.Value("true")
		}
		if _, err := p.Configuration.Set(ctx, map[string]jsontext.Value{"conversation_log.enabled": value}); err != nil {
			return "", err
		}
		if _, err := p.Configuration.Apply(ctx, "reload"); err != nil {
			return "", err
		}
		if enabled {
			return "Запись диалогов включена.", nil
		}
		return "Запись диалогов выключена.", nil
	case "delete_today", "delete_all":
		loc, err := time.LoadLocation(timezoneOf(p))
		if err != nil {
			loc = time.UTC
		}
		var count int
		if action == "delete_today" {
			count, err = p.Logs.DeleteToday(time.Now(), loc)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("История диалогов за сегодня удалена: %d записей.", count), nil
		}
		count, err = p.Logs.DeleteAll()
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Вся история диалогов удалена: %d записей.", count), nil
	default:
		return "", errors.New("unknown privacy action")
	}
}

func timezoneOf(p *privacyControl) string {
	if p == nil || p.Configuration == nil {
		return "UTC"
	}
	p.Configuration.mu.Lock()
	defer p.Configuration.mu.Unlock()
	if tz := p.Configuration.active.AssistantTools.Timezone; tz != "" {
		return tz
	}
	return "UTC"
}
