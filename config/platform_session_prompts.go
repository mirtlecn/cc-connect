package config

import (
	"fmt"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

const platformSessionPromptOption = "session_prompt"

func (p *ProjectConfig) validatePlatformSessionPrompts(prefix string) error {
	for i, platform := range p.Platforms {
		value, exists := platform.Options[platformSessionPromptOption]
		if !exists {
			continue
		}
		if _, ok := value.(string); !ok {
			return fmt.Errorf("config: %s.platforms[%d].options.session_prompt must be a string", prefix, i)
		}
		for j, other := range p.Platforms {
			if i != j && strings.EqualFold(strings.TrimSpace(platform.Type), strings.TrimSpace(other.Type)) {
				return fmt.Errorf("config: %s.platforms[%d].options.session_prompt is ambiguous because platform type %q is configured more than once", prefix, i, platform.Type)
			}
		}
	}
	return nil
}

// PlatformSessionPrompts returns the explicit prompt settings keyed by platform type.
func (p *ProjectConfig) PlatformSessionPrompts() map[string]string {
	prompts := make(map[string]string)
	for _, platform := range p.Platforms {
		if prompt, ok := platform.Options[platformSessionPromptOption].(string); ok {
			prompts[strings.ToLower(strings.TrimSpace(platform.Type))] = prompt
		}
	}
	return prompts
}

func applyPlatformSessionPromptSettings(project *ProjectConfig, prompts map[string]*string) error {
	seen := make(map[string]bool, len(prompts))
	for name, prompt := range prompts {
		kind := strings.ToLower(strings.TrimSpace(name))
		if kind == "" || seen[kind] {
			return fmt.Errorf("%w: duplicate or empty platform %q", core.ErrInvalidPlatformSessionPrompts, name)
		}
		seen[kind] = true
		var platform *PlatformConfig
		for i := range project.Platforms {
			if !strings.EqualFold(strings.TrimSpace(project.Platforms[i].Type), kind) {
				continue
			}
			if platform != nil {
				return fmt.Errorf("%w: platform %q matches multiple configurations", core.ErrInvalidPlatformSessionPrompts, name)
			}
			platform = &project.Platforms[i]
		}
		if platform == nil {
			return fmt.Errorf("%w: unknown platform %q", core.ErrInvalidPlatformSessionPrompts, name)
		}
		if prompt == nil {
			delete(platform.Options, platformSessionPromptOption)
			continue
		}
		if platform.Options == nil {
			platform.Options = map[string]any{}
		}
		platform.Options[platformSessionPromptOption] = *prompt
	}
	return nil
}
