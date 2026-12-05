package core

import (
	"fmt"
	"strings"
	"sync"
)

type platformSessionPromptConfig struct {
	mu       sync.RWMutex
	configMu sync.Mutex
	prompts  map[string]string
	aliases  map[string]string
}

func platformPromptKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// WithPlatformSessionPromptConfig serializes the config operations that load
// or persist session prompts before publishing their new values to the engine.
func (e *Engine) WithPlatformSessionPromptConfig(update func() error) error {
	e.platformSessionPrompts.configMu.Lock()
	defer e.platformSessionPrompts.configMu.Unlock()
	return update()
}

// SetPlatformSessionPromptAliases maps runtime platform names to their
// configuration types. Adapters that use their type as their name need no alias.
func (e *Engine) SetPlatformSessionPromptAliases(aliases map[string]string) {
	settings := &e.platformSessionPrompts
	settings.mu.Lock()
	defer settings.mu.Unlock()
	settings.aliases = make(map[string]string, len(aliases))
	for name, platformType := range aliases {
		settings.aliases[platformPromptKey(name)] = platformPromptKey(platformType)
	}
}

// SetPlatformSessionPrompts replaces the configured prompts for future sessions.
func (e *Engine) SetPlatformSessionPrompts(prompts map[string]string) {
	settings := &e.platformSessionPrompts
	settings.mu.Lock()
	defer settings.mu.Unlock()
	settings.prompts = make(map[string]string, len(prompts))
	for platform, prompt := range prompts {
		settings.prompts[platformPromptKey(platform)] = strings.TrimSpace(prompt)
	}
}

// UpdatePlatformSessionPrompts changes only the selected platforms. A nil
// value restores the default, while an empty string disables the prompt.
func (e *Engine) UpdatePlatformSessionPrompts(prompts map[string]*string) {
	settings := &e.platformSessionPrompts
	settings.mu.Lock()
	defer settings.mu.Unlock()
	if settings.prompts == nil {
		settings.prompts = make(map[string]string, len(prompts))
	}
	for platform, prompt := range prompts {
		key := platformPromptKey(platform)
		if prompt == nil {
			delete(settings.prompts, key)
		} else {
			settings.prompts[key] = strings.TrimSpace(*prompt)
		}
	}
}

func (e *Engine) platformSessionPromptOverride(name string) (string, bool) {
	key := platformPromptKey(name)
	settings := &e.platformSessionPrompts
	settings.mu.RLock()
	defer settings.mu.RUnlock()
	if platformType, ok := settings.aliases[key]; ok {
		key = platformType
	}
	custom, configured := settings.prompts[key]
	return custom, configured
}

func (e *Engine) buildPlatformSessionPrompt(platform Platform, agent Agent) string {
	name := platform.Name()
	custom, configured := e.platformSessionPromptOverride(name)
	if configured && custom == "" {
		return ""
	}

	lang := e.i18n.CurrentLang()
	parts := []string{fmt.Sprintf(i18nT(lang, MsgSessionDeliveryPrompt), name)}
	if e.attachmentSendEnabled.Load() {
		if _, ok := platform.(FileSender); ok {
			parts = append(parts, i18nT(lang, MsgSessionFileCapability))
		}
		if _, ok := platform.(ImageSender); ok {
			parts = append(parts, i18nT(lang, MsgSessionImageCapability))
		}
	} else {
		parts = append(parts, i18nT(lang, MsgSessionAttachmentsDisabled))
	}
	if _, nativeFormatting := agent.(PlatformPromptInjector); !nativeFormatting {
		if provider, ok := platform.(FormattingInstructionProvider); ok {
			if formatting := strings.TrimSpace(provider.FormattingInstructions()); formatting != "" {
				parts = append(parts, formatting)
			}
		}
	}
	if provider, ok := platform.(SessionInstructionProvider); ok {
		if instructions := strings.TrimSpace(provider.SessionInstructions()); instructions != "" {
			parts = append(parts, instructions)
		}
	}
	if custom != "" {
		parts = append(parts, custom)
	}
	return strings.Join(parts, "\n\n") + "\n\n---\n\n"
}

func (s *Session) setPendingChannelPrompt(prompt string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pendingChannelPrompt = nil
	if prompt != "" {
		s.pendingChannelPrompt = &prompt
	}
}

// sendAgentTurn preserves first-turn guidance after a synchronous rejection.
// An accepted synthetic turn uses up the first turn without receiving guidance.
func (s *Session) sendAgentTurn(agent AgentSession, prompt, messageID string, images []ImageAttachment, files []FileAttachment, fromChannel bool) error {
	if agent == nil {
		return fmt.Errorf("agent session became nil")
	}
	s.mu.Lock()
	guidance := s.pendingChannelPrompt
	s.mu.Unlock()
	if guidance != nil && fromChannel {
		prompt = *guidance + prompt
	}
	err := agent.Send(prompt, messageID, images, files)
	if err == nil && guidance != nil {
		s.mu.Lock()
		if s.pendingChannelPrompt == guidance {
			s.pendingChannelPrompt = nil
		}
		s.mu.Unlock()
	}
	return err
}
