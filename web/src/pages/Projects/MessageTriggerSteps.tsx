import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { ArrowDown, ArrowUp, Plus, Trash2 } from 'lucide-react';
import { getMessageTriggerSteps, type MessageTriggerMode, type MessageTriggerRule, type MessageTriggerStep } from '@/api/messageTriggers';
import { Button, Field, Textarea, selectClassName } from '@/components/ui';

interface StepDraft {
  id: number;
  action: MessageTriggerStep['action'];
  prompt: string;
  command: string;
  psFollowUp: boolean;
}

export function createStepDrafts(rule?: MessageTriggerRule): StepDraft[] {
  const steps: MessageTriggerStep[] = rule ? getMessageTriggerSteps(rule) : [{ action: 'agent' }];
  return steps.map((step, index) => ({
    id: index + 1,
    action: step.action,
    prompt: step.action === 'agent' ? step.prompt ?? '' : '',
    command: step.action === 'shell' ? step.command : '',
    psFollowUp: step.action === 'agent' && step.ps_follow_up === true,
  }));
}

function canUseFollowUp(steps: StepDraft[], mode: MessageTriggerMode): boolean {
  return mode === 'direct' && steps.length === 1 && steps[0].action === 'agent' && !steps[0].prompt.trim();
}

export function serializeSteps(steps: StepDraft[], mode: MessageTriggerMode): MessageTriggerStep[] | null {
  if (!steps.length || steps.filter(step => step.action === 'agent').length > 1 ||
      steps.some(step => step.action === 'shell' && !step.command.trim())) return null;

  const allowFollowUp = canUseFollowUp(steps, mode);
  return steps.map(step => {
    if (step.action === 'shell') return { action: 'shell', command: step.command };
    const result: MessageTriggerStep = { action: 'agent', prompt: step.prompt };
    if (allowFollowUp && step.psFollowUp) result.ps_follow_up = true;
    return result;
  });
}

interface StepsProps {
  steps: StepDraft[];
  mode: MessageTriggerMode;
  onChange: (steps: StepDraft[]) => void;
}

export default function MessageTriggerSteps({ steps, mode, onChange }: StepsProps) {
  const { t } = useTranslation();
  const titleId = useId();
  const followUpHintId = useId();
  const hasAgent = steps.some(step => step.action === 'agent');
  const allowFollowUp = canUseFollowUp(steps, mode);

  function updateStep(step: StepDraft) {
    onChange(steps.map(current => current.id === step.id ? step : current));
  }

  function addStep(action: StepDraft['action']) {
    const id = Math.max(0, ...steps.map(step => step.id)) + 1;
    onChange([...steps, { id, action, prompt: '', command: '', psFollowUp: false }]);
  }

  function moveStep(index: number, offset: -1 | 1) {
    const target = index + offset;
    const reordered = [...steps];
    [reordered[index], reordered[target]] = [reordered[target], reordered[index]];
    onChange(reordered);
  }

  return (
    <section aria-labelledby={titleId} className="space-y-3 border-t border-gray-200 pt-4 dark:border-white/10">
      <h3 id={titleId} className="text-sm font-semibold text-gray-900 dark:text-white">{t('messageTriggers.steps')}</h3>
      <p className="text-sm text-gray-600 dark:text-gray-400">{t('messageTriggers.stepsHint')}</p>
      {steps.length === 0 ? (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">{t('messageTriggers.stepsRequired')}</p>
      ) : (
        <ol className="space-y-3">
          {steps.map((step, index) => {
            const stepNumber = { number: index + 1 };
            const moveUp = t('messageTriggers.moveStepUp', stepNumber);
            const moveDown = t('messageTriggers.moveStepDown', stepNumber);
            const remove = t('messageTriggers.removeStep', stepNumber);
            return (
              <li key={step.id}>
                <fieldset className="min-w-0 space-y-3 rounded-lg border border-gray-200 px-4 pb-4 dark:border-white/10">
                  <legend className="px-1 text-sm font-semibold text-gray-900 dark:text-white">{t('messageTriggers.stepNumber', stepNumber)}</legend>
                  <div className="flex flex-wrap items-end gap-2">
                    <div className="min-w-0 flex-1 basis-40">
                      <Field label={t('messageTriggers.action')}>
                        <select className={selectClassName} value={step.action}
                          onChange={event => updateStep({ ...step, action: event.target.value === 'shell' ? 'shell' : 'agent' })}>
                          <option value="agent" disabled={hasAgent && step.action !== 'agent'}>{t('messageTriggers.agent')}</option>
                          <option value="shell">{t('messageTriggers.shell')}</option>
                        </select>
                      </Field>
                    </div>
                    <div className="flex gap-1">
                      <Button type="button" variant="ghost" className="h-11 w-11 p-0" title={moveUp} aria-label={moveUp}
                        onClick={() => moveStep(index, -1)} disabled={index === 0}>
                        <ArrowUp size={16} aria-hidden />
                      </Button>
                      <Button type="button" variant="ghost" className="h-11 w-11 p-0" title={moveDown} aria-label={moveDown}
                        onClick={() => moveStep(index, 1)} disabled={index === steps.length - 1}>
                        <ArrowDown size={16} aria-hidden />
                      </Button>
                      <Button type="button" variant="ghost" className="h-11 w-11 p-0" title={remove} aria-label={remove}
                        onClick={() => onChange(steps.filter(current => current.id !== step.id))}>
                        <Trash2 size={16} aria-hidden />
                      </Button>
                    </div>
                  </div>
                  {step.action === 'agent' ? (
                    <>
                      <Field label={t('messageTriggers.prompt')} hint={t('messageTriggers.promptHint')}>
                        <Textarea rows={3} value={step.prompt} onChange={event => updateStep({ ...step, prompt: event.target.value })} />
                      </Field>
                      <div className="space-y-1">
                        <label className="flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                          <input type="checkbox" checked={allowFollowUp && step.psFollowUp} disabled={!allowFollowUp}
                            onChange={event => updateStep({ ...step, psFollowUp: event.target.checked })}
                            aria-describedby={followUpHintId} className="accent-accent" />
                          {t('messageTriggers.psFollowUp')}
                        </label>
                        <p id={followUpHintId} className="pl-5 text-xs text-gray-500 dark:text-gray-400">{t('messageTriggers.psFollowUpHint')}</p>
                      </div>
                    </>
                  ) : (
                    <Field label={t('messageTriggers.command')} hint={t('messageTriggers.shellHint')}>
                      <Textarea required rows={3} className="font-mono" placeholder="pwd" value={step.command}
                        onChange={event => updateStep({ ...step, command: event.target.value })} />
                    </Field>
                  )}
                </fieldset>
              </li>
            );
          })}
        </ol>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="secondary" size="sm" className="min-h-11" onClick={() => addStep('shell')}>
          <Plus size={14} aria-hidden />{t('messageTriggers.addShellStep')}
        </Button>
        <Button type="button" variant="secondary" size="sm" className="min-h-11" onClick={() => addStep('agent')} disabled={hasAgent}>
          <Plus size={14} aria-hidden />{t('messageTriggers.addAgentStep')}
        </Button>
      </div>
    </section>
  );
}
