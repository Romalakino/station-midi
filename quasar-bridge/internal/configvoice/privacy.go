package configvoice

import (
	"regexp"
	"strings"
)

var privacyToggle = regexp.MustCompile(`(?i)^(?:алиса[,\s]+)?(?:пожалуйста[,\s]+)?(включи|выключи|отключи)\s+(?:запись|запись\s+диалогов|журнал\s+диалогов)(?:[,\s]+пожалуйста)?[.!?,\s]*$`)

var privacyDelete = regexp.MustCompile(`(?i)^(?:алиса[,\s]+)?(?:пожалуйста[,\s]+)?удали\s+(?:историю|журнал|записи)(?:\s+диалогов)?\s+(за\s+сегодня|сегодня|за\s+всё|за\s+все|всё|все|полностью)(?:[,\s]+пожалуйста)?[.!?,\s]*$`)

// PrivacyCommand accepts whole commands only and never inherits dialogue
// context. A random phrase that mentions the log must not change privacy.
// Actions: "on", "off", "delete_today", "delete_all".
func PrivacyCommand(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if match := privacyToggle.FindStringSubmatch(text); match != nil {
		if strings.EqualFold(match[1], "включи") {
			return "on", true
		}
		return "off", true
	}
	if match := privacyDelete.FindStringSubmatch(text); match != nil {
		tail := strings.ToLower(match[1])
		if strings.Contains(tail, "сегодня") {
			return "delete_today", true
		}
		return "delete_all", true
	}
	return "", false
}
