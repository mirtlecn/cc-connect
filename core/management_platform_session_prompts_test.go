package core

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagementPlatformSessionPromptsSaveBeforePublishing(t *testing.T) {
	m, server, e := testManagementServer(t, "token")
	e.SetPlatformSessionPromptAliases(map[string]string{"custom-feishu": "feishu"})
	e.SetPlatformSessionPrompts(map[string]string{"feishu": "before", "telegram": "keep"})
	url := server.URL + "/api/v1/projects/test-project"
	var saveErr = errors.New("test save failure")
	var saved map[string]*string
	m.SetSaveProjectSettings(func(project string, update ProjectSettingsUpdate) error {
		if project != "test-project" {
			t.Errorf("save project = %q", project)
		}
		saved = update.PlatformSessionPrompts
		return saveErr
	})

	response := mgmtPatch(t, url, "token", map[string]any{
		"language":                 "zh",
		"platform_session_prompts": map[string]any{"Feishu": "  after\nline two  "},
	})
	if response.OK || response.Error == "" || strings.Contains(response.Error, saveErr.Error()) {
		t.Fatalf("failed save reported success or exposed its underlying error: %+v", response)
	}
	if got, present := e.platformSessionPromptOverride("custom-feishu"); !present || got != "before" {
		t.Fatalf("failed save changed runtime prompt to %q (present %v)", got, present)
	}
	if got := e.i18n.CurrentLang(); got != LangEnglish {
		t.Fatalf("failed save changed runtime language to %q", got)
	}

	saveErr = nil
	response = mgmtPatch(t, url, "token", map[string]any{
		"platform_session_prompts": map[string]any{"Feishu": "  after\nline two  "},
	})
	if !response.OK || saved["feishu"] == nil || *saved["feishu"] != "  after\nline two  " {
		t.Fatalf("valid update failed or was changed before saving: response=%+v patch=%v", response, saved)
	}
	if got, present := e.platformSessionPromptOverride("custom-feishu"); !present || strings.TrimSpace(got) != "after\nline two" {
		t.Fatalf("successful save did not update the aliased platform, got %q (present %v)", got, present)
	}
	if got, _ := e.platformSessionPromptOverride("telegram"); got != "keep" {
		t.Fatalf("platform patch changed a different channel, got %q", got)
	}

	response = mgmtPatch(t, url, "token", map[string]any{
		"platform_session_prompts": map[string]any{"feishu": ""},
	})
	if got, present := e.platformSessionPromptOverride("custom-feishu"); !response.OK || !present || got != "" {
		t.Fatalf("empty string must turn off the prompt, got %q (present %v)", got, present)
	}
	response = mgmtPatch(t, url, "token", map[string]any{
		"platform_session_prompts": map[string]any{"feishu": nil},
	})
	if got, present := e.platformSessionPromptOverride("custom-feishu"); !response.OK || present {
		t.Fatalf("null must restore the default, got %q (present %v)", got, present)
	}
}

func TestManagementPlatformSessionPromptsRejectInvalidOrRemoteUpdates(t *testing.T) {
	m, _, e := testManagementServer(t, "")
	m.SetSaveProjectSettings(func(_ string, update ProjectSettingsUpdate) error {
		if _, unknown := update.PlatformSessionPrompts["unknown"]; unknown {
			return ErrInvalidPlatformSessionPrompts
		}
		t.Error("invalid or unauthorized update reached persistence")
		return nil
	})
	for _, tt := range []struct {
		name   string
		body   string
		origin string
		want   int
	}{
		{"duplicate exact key", `{"platform_session_prompts":{"feishu":"one","feishu":null}}`, "", http.StatusBadRequest},
		{"duplicate normalized key", `{"platform_session_prompts":{"feishu":"one"," Feishu ":null}}`, "", http.StatusBadRequest},
		{"duplicate settings object", `{"platform_session_prompts":{},"platform_session_prompts":{"feishu":"one"}}`, "", http.StatusBadRequest},
		{"unknown platform", `{"platform_session_prompts":{"unknown":null}}`, "", http.StatusBadRequest},
		{"non-string value", `{"platform_session_prompts":{"feishu":true}}`, "", http.StatusBadRequest},
		{"cross origin without token", `{"platform_session_prompts":{"feishu":"one"}}`, "http://remote.example", http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPatch, "http://localhost/api/v1/projects/test-project", strings.NewReader(tt.body))
			req.RemoteAddr = "127.0.0.1:13482"
			req.Header.Set("Origin", tt.origin)
			response := httptest.NewRecorder()
			m.handleProjectDetail(response, req, "test-project", e)
			if response.Code != tt.want {
				t.Fatalf("status = %d, want %d: %s", response.Code, tt.want, response.Body.String())
			}
		})
	}
}
