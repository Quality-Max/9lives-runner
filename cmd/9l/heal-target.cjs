// Loaded only for the isolated native verification. Playwright's in-process
// server supplies the exact ElementHandle that passed pointer actionability.
const fs = require('node:fs');
const path = require('node:path');
const { createRequire } = require('node:module');

try {
  const request = JSON.parse(process.env.NINELIVES_HEAL_REVIEW);
  const local = createRequire(request.spec);
  const entry = createRequire(local.resolve('@playwright/test')).resolve('playwright');
  const fromPlaywright = createRequire(entry);
  const core = fromPlaywright('playwright-core');
  const version = fromPlaywright('playwright-core/package.json').version;
  if (version === '1.65.1' || version === '1.66.0')
    install(core._connection.toImpl(core).instrumentation, request);
} catch {
  // A different installation or transport may not supply this hook.
}

function install(instrumentation, { spec, directory, action, visual }) {
  const calls = new WeakMap();
  const physicalSpec = fs.realpathSync(spec);
  instrumentation.addListener({
    onBeforeCall({ metadata }) {
      try {
        const { location, method, params, type } = metadata;
        if (!location || method !== action.method || type !== 'Frame' ||
            metadata.internal || fs.realpathSync(location.file) !== physicalSpec)
          return;
        const { line, column } = location;
        if (line < action.startLine || line > action.endLine ||
            (line === action.startLine && column < action.startColumn) ||
            (line === action.endLine && column > action.endColumn))
          return;
        // A second invocation (retry, project, loop, etc.) is ambiguous,
        // even if it never reaches the browser input hook.
        try {
          fs.writeFileSync(path.join(directory, 'invoked'), '', { flag: 'wx', mode: 0o600 });
        } catch {
          fs.writeFileSync(path.join(directory, 'ambiguous'), '', { mode: 0o600 });
          return;
        }
        if (!params.force && !params.trial)
          calls.set(metadata, { count: 0, location: { line, column } });
      } catch {
        // Review evidence never controls the Playwright result.
      }
    },
    async onBeforeInputAction(progress, handle, point, box) {
      const call = calls.get(progress.metadata);
      if (!call)
        return;
      call.count++;
      if (call.count !== 1 || !handle.evaluateInUtility ||
          handle.attribution.browser?.options.name !== 'chromium')
        return;
      try {
        // Keep instrumentation bounded even if the frame is detaching.
        let timer;
        try {
          call.target = await Promise.race([
            handle.evaluateInUtility(observe, {}),
            new Promise(resolve => { timer = setTimeout(resolve, 200); }),
          ]);
        } finally {
          clearTimeout(timer);
        }
        if (visual && box && point)
          call.geometry = [box.x, box.y, box.width, box.height, point.x, point.y];
      } catch {
        // A detached/retried action yields unavailable evidence.
      }
    },
    onAfterCall({ metadata }) {
      const call = calls.get(metadata);
      if (!call || metadata.error || call.count !== 1 || !call.target?.tag)
        return;
      const evidence = {
        version: 1,
        runId: process.env.NINELIVES_RUN_ID,
        jobId: process.env.NINELIVES_JOB_ID,
        attemptId: process.env.NINELIVES_ATTEMPT_ID,
        method: action.method,
        ...call.location,
        target: call.target,
        geometry: call.geometry,
      };
      try {
        fs.writeFileSync(path.join(directory, 'observed.json'), JSON.stringify(evidence), { flag: 'wx', mode: 0o600 });
      } catch {
        // Missing or incomplete files are rejected by the caller.
      }
    },
  }, null);
}

async function observe([injected, resolved]) {
  const mask = '[data-9l-mask]';
  if (!resolved?.isConnected || resolved.closest(mask))
    return;
  const text = value => {
    if (typeof value !== 'string' || value.length > 240)
      return '';
    return value.replace(/[\u0000-\u001f\u007f-\u009f\u202a-\u202e\u2066-\u2069]/g, ' ')
      .replace(/\b(?:bearer|basic)\s+\S+/gi, '[REDACTED]')
      .replace(/\b(?:api[-_]?key|(?:access[-_]?)?token|secret|password|authorization)\s*[:=]\s*\S+/gi, '[REDACTED]')
      .replace(/\beyJ[\w-]+\.[\w-]+\.[\w-]+\b/g, '[REDACTED]')
      .replace(/\b\S+:\/\/\S+/g, '[REDACTED]')
      .replace(/\b[^\s@]+@[^\s@]+\.[^\s@]+\b/g, '[REDACTED]')
      .trim();
  };
  const key = node => {
    const root = node.getRootNode();
    for (const attribute of ['data-testid', 'id']) {
      const raw = node.getAttribute(attribute);
      const value = text(raw);
      if (value !== raw || !/^[a-zA-Z][a-zA-Z0-9._:-]{0,79}$/.test(value))
        continue;
      const matches = root.querySelectorAll(`[${attribute}="${CSS.escape(value)}"]`);
      if (matches.length === 1 && matches[0] === node)
        return { attribute, value, scope: root === document && window === window.top ? 'main_document' : 'local_root' };
    }
  };
  const read = async (node, expression) => (await injected.expectSingleElement(node, { expression, expectedText: [{ string: "" }] }, true)).received;
  const parent = node => node.parentElement || node.getRootNode()?.host;
  const control = /^(button|link|checkbox|radio|switch|textbox|searchbox|combobox|menuitem|option|tab|slider|spinbutton|listbox)$/;
  const region = /^(row|form|dialog|alertdialog)$/;
  let semantic;
  let role;
  let context;
  for (let node = resolved, depth = 0; node; node = parent(node), depth++) {
    if (depth >= 24 || node.matches(mask))
      return;
    const nodeRole = await read(node, 'to.have.role');
    if (!semantic && (control.test(nodeRole) || (node === resolved && nodeRole && !['generic', 'presentation', 'none'].includes(nodeRole)))) {
      semantic = node;
      role = nodeRole;
    }
    const kind = region.test(nodeRole) ? nodeRole : node.localName === 'form' ? 'form' : '';
    if (!context && kind && node !== resolved) {
      const label = kind === 'row' ? node.querySelector('th[scope="row"], [role="rowheader"]') : node;
      context = { kind, key: key(node), name: await name(label) };
    }
  }
  async function name(node) {
    // Embedded controls can contribute live values to an accessible name.
    // Omit such labels, as well as explicitly masked subtrees.
    const risky = 'input,textarea,select,[contenteditable],[role="textbox"],[role="combobox"],[role="listbox"],[role="slider"],[role="spinbutton"],' + mask;
    if (!node || node.matches(mask))
      return '';
    const explicit = node.getAttribute('aria-label');
    const unsafeContent = !safeSubtree(node);
    const visited = new Set();
    function safeLabel(label) {
      if (visited.has(label) || visited.size >= 24 || masked(label) || label.matches(risky) || !safeSubtree(label))
        return false;
      visited.add(label);
      const refs = label.getAttribute('aria-labelledby');
      if (!refs)
        return true;
      if (refs.length > 240)
        return false;
      return refs.trim().split(/\s+/).every(id => {
        const reference = label.getRootNode().getElementById?.(id);
        return reference && safeLabel(reference);
      });
    }
    function safeSubtree(label) {
      const walker = document.createTreeWalker(label, NodeFilter.SHOW_ELEMENT);
      for (let child = label, count = 0; child; child = walker.nextNode(), count++) {
        // Avoid names derived through a shadow tree or slot we did not inspect.
        if (count >= 128 || child.shadowRoot || child.localName === 'slot' ||
            child.localName.includes('-') || (child !== label && child.matches(risky)))
          return false;
      }
      return true;
    }
    function masked(label) {
      for (let node = label, depth = 0; node; node = parent(node), depth++) {
        if (depth >= 24 || node.matches(mask))
          return true;
      }
      return false;
    }
    const refs = node.getAttribute('aria-labelledby');
    if (unsafeContent && (!explicit || refs))
      return '';
    if (refs && (refs.length > 240 || !refs.trim().split(/\s+/).every(id => {
      const label = node.getRootNode().getElementById?.(id);
      return label && safeLabel(label);
    })))
      return '';
    if (node.labels && !Array.from(node.labels).every(label => !masked(label) && safeSubtree(label)))
      return '';
    // A submit/reset/button input's value is its accessible name. Omit it.
    if (node.matches('input[type=submit i],input[type=reset i],input[type=button i]'))
      return '';
    const value = await read(node, 'to.have.accessible.name');
    return unsafeContent && value !== explicit.trim().replace(/\s+/g, ' ') ? '' : text(value);
  }
  return {
    tag: resolved.localName,
    role,
    name: await name(semantic),
    semanticAncestor: !!semantic && semantic !== resolved,
    key: key(resolved),
    context,
    contextStatus: context?.key || context?.name ? 'observed' : 'unavailable',
  };
}
