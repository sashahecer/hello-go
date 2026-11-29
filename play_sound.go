package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
)

var PlaySoundDefinition = ToolDefinition{
	Name: "play_sound",
	Description: `Play a short sound to signal that a task is finished.

Sounds: 'notify' (default), 'default', 'warning', 'error', 'question' (Windows
system sounds) or 'beep' (custom tone, accepts optional frequency in Hz and
duration_ms). Windows only.`,
	InputSchema: PlaySoundInputSchema,
	Function:    PlaySound,
}

type PlaySoundInput struct {
	Sound      string `json:"sound,omitempty" jsonschema_description:"Optional sound name: notify, default, warning, error, question, or beep. Defaults to notify."`
	Frequency  int    `json:"frequency,omitempty" jsonschema_description:"Optional tone frequency in Hz (37-32767) for the 'beep' sound. Defaults to 800."`
	DurationMS int    `json:"duration_ms,omitempty" jsonschema_description:"Optional duration in milliseconds for the 'beep' sound. Defaults to 300."`
}

var PlaySoundInputSchema = GenerateSchema[PlaySoundInput]()

var (
	modUser32      = syscall.NewLazyDLL("user32.dll")
	procMessageBeep = modUser32.NewProc("MessageBeep")
)

// MessageBeep types (user32.dll).
const (
	mbSimpleBeep  = 0xFFFFFFFF
	mbIconError   = 0x00000010
	mbIconQuestn  = 0x00000020
	mbIconWarning = 0x00000030
	mbIconAsterisk = 0x00000040
)

func PlaySound(input json.RawMessage) (string, error) {
	soundInput := PlaySoundInput{}
	if err := json.Unmarshal(input, &soundInput); err != nil {
		return "", fmt.Errorf("invalid tool input: %w", err)
	}

	sound := strings.ToLower(strings.TrimSpace(soundInput.Sound))
	if sound == "" {
		sound = "notify"
	}

	switch sound {
	case "beep":
		freq := soundInput.Frequency
		if freq < 37 || freq > 32767 {
			freq = 800
		}
		duration := soundInput.DurationMS
		if duration <= 0 {
			duration = 300
		}
		cmd := exec.Command("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("[console]::beep(%d,%d)", freq, duration))
		if err := cmd.Run(); err != nil {
			// powershell failed; fall back to a system notify sound
			messageBeep(mbIconAsterisk)
			return fmt.Sprintf("powershell beep failed (%v), played the system notify sound instead", err), nil
		}
		return fmt.Sprintf("played beep: %d Hz for %d ms", freq, duration), nil
	case "default":
		messageBeep(mbSimpleBeep)
	case "notify":
		messageBeep(mbIconAsterisk)
	case "error":
		messageBeep(mbIconError)
	case "warning":
		messageBeep(mbIconWarning)
	case "question":
		messageBeep(mbIconQuestn)
	default:
		return "", fmt.Errorf("unknown sound %q; use notify, default, warning, error, question or beep", soundInput.Sound)
	}

	return fmt.Sprintf("played %s sound", sound), nil
}

// messageBeep calls MessageBeep from user32.dll.
func messageBeep(beepType uintptr) error {
	ret, _, _ := procMessageBeep.Call(beepType)
	if ret == 0 {
		return fmt.Errorf("MessageBeep failed")
	}
	return nil
}