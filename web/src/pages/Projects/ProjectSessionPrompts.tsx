import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { updateProject, type PlatformConfigInfo } from '@/api/projects';
import { Button, Card, Field, Textarea, selectClassName } from '@/components/ui';
import { platformMeta } from '@/lib/platformMeta';

type PromptMode = 'default' | 'append' | 'disabled';
type PromptDraft = { mode: PromptMode; text: string };
type PromptChanges = Record<string, string | null>;

function readPrompt(value: string | undefined): PromptDraft {
  if (value === undefined) return { mode: 'default', text: '' };
  if (!value.trim()) return { mode: 'disabled', text: '' };
  return { mode: 'append', text: value };
}

function groupPlatformConfigs(platforms: PlatformConfigInfo[]): Map<string, PlatformConfigInfo[]> {
  const groups = new Map<string, PlatformConfigInfo[]>();
  for (const platform of platforms) {
    const key = platform.type.trim().toLowerCase();
    const group = groups.get(key);
    if (group) group.push(platform);
    else groups.set(key, [platform]);
  }
  return groups;
}

export function sessionPromptChanges(platforms: PlatformConfigInfo[], drafts: Partial<Record<string, PromptDraft>>): PromptChanges | null {
  const changes: [string, string | null][] = [];
  for (const group of groupPlatformConfigs(platforms).values()) {
    if (group.length !== 1) continue;
    const [platform] = group;
    const draft = drafts[platform.type];
    if (!draft) continue;
    if (draft.mode === 'append' && !draft.text.trim()) return null;
    const current = readPrompt(platform.session_prompt);
    if (draft.mode !== current.mode || (draft.mode === 'append' && draft.text !== current.text)) {
      const value = draft.mode === 'default' ? null : draft.mode === 'disabled' ? '' : draft.text;
      changes.push([platform.type, value]);
    }
  }
  return Object.fromEntries(changes);
}

interface Props {
  projectName: string;
  platforms: PlatformConfigInfo[];
  onSaved: (changes: PromptChanges) => void;
}

export default function ProjectSessionPrompts({ projectName, platforms, onSaved }: Props) {
  const { t } = useTranslation();
  const [drafts, setDrafts] = useState<Partial<Record<string, PromptDraft>>>({});
  const [saving, setSaving] = useState(false);
  const [feedback, setFeedback] = useState<{ saved: true } | { saved: false; message: string }>();
  const changes = sessionPromptChanges(platforms, drafts);
  const canSave = changes !== null && Object.keys(changes).length > 0;

  function updateDraft(platform: PlatformConfigInfo, update: Partial<PromptDraft>) {
    setDrafts(previous => ({
      ...previous,
      [platform.type]: { ...(previous[platform.type] ?? readPrompt(platform.session_prompt)), ...update },
    }));
    setFeedback(undefined);
  }

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!canSave || !changes || saving) return;
    setSaving(true);
    setFeedback(undefined);
    try {
      await updateProject(projectName, { platform_session_prompts: changes });
      onSaved(changes);
      setDrafts({});
      setFeedback({ saved: true });
    } catch (error) {
      setFeedback({ saved: false, message: error instanceof Error ? error.message : String(error) });
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card className="space-y-4">
      <div>
        <h3 className="text-sm font-semibold text-gray-900 dark:text-white">{t('sessionPrompts.title')}</h3>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('sessionPrompts.hint')}</p>
      </div>
      <form onSubmit={save} className="max-w-lg space-y-4" aria-busy={saving}>
        <fieldset disabled={saving} className="min-w-0 space-y-4">
          {Array.from(groupPlatformConfigs(platforms), ([key, group]) => {
            const [platform] = group;
            const draft = group.length === 1 ? drafts[platform.type] ?? readPrompt(platform.session_prompt) : undefined;
            const missingText = draft?.mode === 'append' && !draft.text.trim();
            return (
              <fieldset key={key} className="min-w-0 space-y-3">
                <legend className="mb-2 text-sm font-semibold text-gray-900 dark:text-gray-100">{platformMeta[key]?.label ?? platform.type}</legend>
                {draft ? (
                  <>
                    <Field label={t('sessionPrompts.mode')}>
                      <select value={draft.mode} className={selectClassName} onChange={event => updateDraft(platform, { mode: event.target.value as PromptMode })}>
                        <option value="default">{t('sessionPrompts.default')}</option>
                        <option value="append">{t('sessionPrompts.append')}</option>
                        <option value="disabled">{t('sessionPrompts.disabled')}</option>
                      </select>
                    </Field>
                    {draft.mode === 'append' && (
                      <Field label={t('sessionPrompts.content')} hint={missingText ? t('sessionPrompts.required') : undefined}>
                        <Textarea rows={4} required value={draft.text} aria-invalid={missingText}
                          onChange={event => updateDraft(platform, { text: event.target.value })} />
                      </Field>
                    )}
                  </>
                ) : <p className="text-sm text-gray-500 dark:text-gray-400">{t('sessionPrompts.duplicate')}</p>}
              </fieldset>
            );
          })}
        </fieldset>
        <Button type="submit" loading={saving} disabled={!canSave}>{t('sessionPrompts.save')}</Button>
        {feedback?.saved && <p role="status" className="text-sm text-emerald-700 dark:text-emerald-300">{t('sessionPrompts.saved')}</p>}
        {feedback && !feedback.saved && <p role="alert" className="text-sm text-red-600 dark:text-red-400">{t('sessionPrompts.error', { error: feedback.message })}</p>}
      </form>
    </Card>
  );
}
