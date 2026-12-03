import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { createInstance } from 'i18next';
import { createElement as h } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { I18nextProvider } from 'react-i18next';
import { createServer } from 'vite';

const webRoot = fileURLToPath(new URL('../../../', import.meta.url));
const i18n = createInstance();
const baseRule = { name: 'Check', enabled: true, platform: 'feishu', group_match: 'or', groups: [], trigger_mode: 'direct' };
let server, Steps, createStepDrafts, serializeSteps, saveMessageTriggers;

before(async () => {
  const translation = JSON.parse(readFileSync(new URL('../../i18n/locales/en.json', import.meta.url), 'utf8'));
  await i18n.init({ lng: 'en', showSupportNotice: false, resources: { en: { translation } } });
  server = await createServer({
    root: webRoot,
    server: { middlewareMode: true, hmr: false, ws: false, watch: null },
    optimizeDeps: { noDiscovery: true, include: [] },
    appType: 'custom',
    logLevel: 'silent',
  });
  ({ default: Steps, createStepDrafts, serializeSteps } = await server.ssrLoadModule('/src/pages/Projects/MessageTriggerSteps.tsx'));
  ({ saveMessageTriggers } = await server.ssrLoadModule('/src/api/messageTriggers.ts'));
});

after(async () => { await server?.close(); });

test('default and legacy actions open as a single step', () => {
  assert.deepEqual(serializeSteps(createStepDrafts(), 'direct'), [{ action: 'agent', prompt: '' }]);
  const shell = { ...baseRule, action: 'shell', command: 'echo old' };
  assert.deepEqual(serializeSteps(createStepDrafts(shell), 'direct'), [{ action: 'shell', command: 'echo old' }]);
  const agent = { ...baseRule, action: 'agent', ps_follow_up: true };
  assert.deepEqual(serializeSteps(createStepDrafts(agent), 'direct'), [{ action: 'agent', prompt: '', ps_follow_up: true }]);
});

test('step drafts keep UI reordering and support shell-only rules', () => {
  const steps = [{ action: 'shell', command: 'echo before' }, { action: 'agent', prompt: 'Review' }, { action: 'shell', command: 'echo after' }];
  const [before, agent, after] = createStepDrafts({ ...baseRule, steps });
  assert.deepEqual(serializeSteps([after, agent, before], 'direct'), [steps[2], steps[1], steps[0]]);
  assert.deepEqual(serializeSteps([before, after], 'direct'), [steps[0], steps[2]]);
});

test('empty steps, duplicate Agent steps and blank shell commands are invalid', () => {
  assert.equal(serializeSteps(createStepDrafts({ ...baseRule, steps: [] }), 'direct'), null);
  const [agent] = createStepDrafts();
  assert.equal(serializeSteps([agent, { ...agent, id: 2 }], 'direct'), null);
  const steps = [{ action: 'shell', command: '   ' }];
  assert.equal(serializeSteps(createStepDrafts({ ...baseRule, steps }), 'direct'), null);
});

test('follow-up is saved only for one direct Agent step without a prompt', () => {
  const [agent] = createStepDrafts({ ...baseRule, action: 'agent', ps_follow_up: true });
  const [shell] = createStepDrafts({ ...baseRule, action: 'shell', command: 'pwd' });
  assert.deepEqual(serializeSteps([agent], 'manual'), [{ action: 'agent', prompt: '' }]);
  assert.deepEqual(serializeSteps([agent], 'intent'), [{ action: 'agent', prompt: '' }]);
  assert.deepEqual(serializeSteps([agent, { ...shell, id: 2 }], 'direct'), [
    { action: 'agent', prompt: '' }, { action: 'shell', command: 'pwd' },
  ]);
  assert.deepEqual(serializeSteps([{ ...agent, prompt: 'Review' }], 'direct'), [{ action: 'agent', prompt: 'Review' }]);
});

test('saving a new ordered rule keeps untouched legacy rules in their original format', async t => {
  const legacy = { ...baseRule, action: 'agent', ps_follow_up: true };
  const steps = [{ action: 'shell', command: 'pwd' }, { action: 'agent', prompt: 'Review' }];
  const updated = { ...baseRule, name: 'New check', steps, cc_enabled: true, cc_user_ids: ['ou_admin'] };
  const rules = [legacy, updated];
  const fetchMock = t.mock.method(globalThis, 'fetch', async (url, request) => {
    assert.equal(url, '/api/v1/projects/a%20b/message-triggers');
    assert.equal(request.method, 'PUT');
    assert.deepEqual(JSON.parse(request.body), { rules, revision: 'r0' });
    return Response.json({ ok: true, data: { rules, revision: 'r1' } });
  });
  const saved = await saveMessageTriggers('a b', rules, 'r0');
  assert.equal(fetchMock.mock.callCount(), 1);
  assert.deepEqual(saved.rules, rules);
});

test('step controls expose order and disable unavailable actions', () => {
  const steps = createStepDrafts({ ...baseRule, steps: [{ action: 'agent' }, { action: 'shell', command: 'pwd' }] });
  const html = renderToStaticMarkup(h(I18nextProvider, { i18n }, h(Steps, { steps, mode: 'direct', onChange() {} })));
  assert.match(html, /Step 1<\/legend>[\s\S]*Step 2<\/legend>/);
  for (const [label, disabled] of [['Move step 1 up', true], ['Move step 1 down', false], ['Move step 2 down', true], ['Delete step 1', false]]) {
    const control = html.match(/<button\b[^>]*>/g)?.find(tag => tag.includes(`aria-label="${label}"`));
    assert.ok(control, `Missing ${label} button`);
    assert.equal(control.includes(' disabled=""'), disabled, label);
  }
  const followUp = html.match(/<input\b[^>]*type="checkbox"[^>]*>/)?.[0];
  assert.ok(followUp?.includes(' disabled=""'), 'Follow-up must be disabled for a multistep rule');
  const addAgent = html.match(/<button\b[^>]*>[\s\S]*?<\/button>/g)?.find(button => button.endsWith('Add Agent step</button>'));
  assert.match(addAgent ?? '', /^<button\b[^>]* disabled=""/);
});
