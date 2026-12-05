package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
)

// ErrInvalidPlatformSessionPrompts identifies an invalid project settings patch.
var ErrInvalidPlatformSessionPrompts = errors.New("invalid platform session prompts")

// Decode separately so repeated JSON keys cannot silently overwrite each other.
type platformSessionPromptUpdates map[string]*string

func (updates *platformSessionPromptUpdates) UnmarshalJSON(data []byte) error {
	if *updates != nil {
		return fmt.Errorf("platform_session_prompts was specified more than once")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return fmt.Errorf("platform_session_prompts must be an object")
	}
	prompts := make(platformSessionPromptUpdates)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return err
		}
		platform := strings.ToLower(strings.TrimSpace(key.(string)))
		if _, exists := prompts[platform]; platform == "" || exists {
			return fmt.Errorf("platform_session_prompts contains a duplicate or empty platform key")
		}
		var value *string
		if err := decoder.Decode(&value); err != nil {
			return fmt.Errorf("platform_session_prompts values must be strings or null")
		}
		prompts[platform] = value
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	*updates = prompts
	return nil
}

func (m *ManagementServer) savePlatformSessionPromptSettings(w http.ResponseWriter, name string, e *Engine, patch ProjectSettingsUpdate) bool {
	if m.saveProjectSettings == nil {
		mgmtError(w, http.StatusServiceUnavailable, "project settings cannot be saved")
		return false
	}
	err := e.WithPlatformSessionPromptConfig(func() error {
		if err := m.saveProjectSettings(name, patch); err != nil {
			return err
		}
		e.UpdatePlatformSessionPrompts(patch.PlatformSessionPrompts)
		return nil
	})
	switch {
	case errors.Is(err, ErrInvalidPlatformSessionPrompts):
		mgmtError(w, http.StatusBadRequest, err.Error())
	case err != nil:
		slog.Warn("management: platform session prompt settings could not be saved", "project", name)
		mgmtError(w, http.StatusInternalServerError, "platform session prompt settings could not be saved")
	default:
		return true
	}
	return false
}
