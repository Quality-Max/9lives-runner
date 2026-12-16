import {setTimeout as delay} from 'node:timers/promises';
import {controlPattern, type TargetApp, type TargetOperation, type TargetPoint} from './targets';

type Wait = {timeout?: number};
type Conditions = Wait & {enabled?: boolean; checked?: boolean};
export type NativeStepsOptions = Wait & {
  /** Exact legacy selector -> reviewed test ID or native alias. */
  selectors?: Readonly<Record<string, string>>;
};

function validId(id: string) {
  if (typeof id !== 'string' || !controlPattern.test(id)) throw new Error('9lives: invalid_control');
  return id;
}

function conditions(options: Conditions, fallback: number) {
  if (!options || typeof options !== 'object' || Array.isArray(options) ||
      ![null, Object.prototype].includes(Object.getPrototypeOf(options)) ||
      Object.keys(options).some(key => !['timeout', 'enabled', 'checked'].includes(key))) {
    throw new Error('9lives: invalid_conditions');
  }
  const {timeout = fallback, enabled, checked} = options;
  if ((Object.hasOwn(options, 'enabled') && typeof enabled !== 'boolean') ||
      (Object.hasOwn(options, 'checked') && typeof checked !== 'boolean')) {
    throw new Error('9lives: invalid_conditions');
  }
  return {timeout, enabled, checked};
}

function duration(ms: number) {
  if (!Number.isSafeInteger(ms) || ms < 1 || ms > 60_000) throw new Error('9lives: invalid_timeout');
  return ms;
}

// A multi-step wait has one wall-clock budget. Never dispatch an input after it expires.
function budget(ms: number) {
  const end = performance.now() + duration(ms);
  return () => {
    const left = Math.ceil(end - performance.now());
    if (left < 1) throw new Error('9lives: operation_timeout');
    return left;
  };
}

/** A small migration surface for step libraries. All device I/O goes through the active app fixture. */
export class NativeSteps {
  private readonly timeout: number;
  private readonly selectors = new Map<string, string>();

  constructor(private readonly app: TargetApp, options: NativeStepsOptions = {}) {
    this.timeout = duration(options.timeout ?? 15_000);
    for (const [selector, id] of Object.entries(options.selectors ?? {})) {
      if (!selector.trim() || selector.startsWith('id=')) throw new Error('9lives: invalid_selector');
      this.selectors.set(selector, validId(id));
    }
    if ('buttonLabels' in options || 'textLabels' in options) throw new Error('9lives: configure_labels_on_driver');
  }

  supports(operation: TargetOperation) { return this.app.supports(operation); }

  private require(operation: TargetOperation) {
    if (!this.supports(operation)) throw new Error('9lives: unsupported_operation');
  }

  private resolve(selector: string) {
    if (typeof selector !== 'string') throw new Error('9lives: unsupported_selector');
    if (selector.startsWith('id=')) return validId(selector.slice(3));
    const id = this.selectors.get(selector);
    if (!id) throw new Error('9lives: unsupported_selector');
    return id;
  }

  private label(text: string) {
    const id = this.app.resolveExactLabel(text);
    if (!id) throw new Error('9lives: unmapped_label');
    return id;
  }

  /** No session, server, selector evaluation or coordinate fallback. */
  readonly driver = {
    $: (selector: string) => this.byId(this.resolve(selector)),
    getWindowSize: async () => { this.require('viewport'); return this.app.viewport(); },
    back: async () => { this.require('back'); await this.app.back(); },
    execute: async (command: 'mobile: clickGesture', point: TargetPoint) => {
      if (command !== 'mobile: clickGesture' || !point || Object.keys(point).some(k => k !== 'x' && k !== 'y')) {
        throw new Error('9lives: unsupported_gesture');
      }
      await this.tapAt(point);
    },
  };

  byId(id: string) {
    const control = this.app.getByTestId(validId(id));
    return {
      id,
      click: (...args: never[]) => {
        if (args.length) throw new Error('9lives: unsupported_click_options');
        return control.tap({timeoutMs: this.timeout});
      },
      setValue: (value: string) => control.fill(value, {timeoutMs: this.timeout}),
      getText: () => control.text({timeoutMs: this.timeout}),
      isDisplayed: () => control.isVisible(),
      waitForDisplayed: async ({timeout = this.timeout, reverse = false}: Wait & {reverse?: boolean} = {}) => {
        if (typeof reverse !== 'boolean') throw new Error('9lives: invalid_value');
        if (reverse) await control.toBeHidden(duration(timeout));
        else await control.toBeVisible(duration(timeout));
        return true;
      },
    };
  }

  isVisible(id: string) { return this.byId(id).isDisplayed(); }

  async waitId(id: string, options: Conditions = {}) {
    const {timeout, enabled, checked} = conditions(options, this.timeout);
    const element = this.byId(id);
    if (enabled === undefined && checked === undefined) await element.waitForDisplayed({timeout});
    else await this.app.getByTestId(id).toMatchState({enabled, checked}, duration(timeout));
    return element;
  }

  async tap(id: string, options: Conditions = {}) {
    const {timeout, enabled, checked} = conditions(options, this.timeout);
    const left = budget(timeout);
    const control = this.app.getByTestId(validId(id));
    const when = enabled === undefined && checked === undefined ? undefined : {enabled, checked};
    if (when) {
      if (enabled === false) throw new Error('9lives: disabled_tap');
      await control.toMatchState(when, left());
    }
    await control.tap({timeoutMs: left(), when});
    return this.byId(id);
  }

  type(id: string, value: string, {timeout = this.timeout, submit}: Wait & {submit?: boolean} = {}) {
    return this.app.getByTestId(validId(id)).fill(value, {timeoutMs: duration(timeout), submit});
  }

  waitText(text: string, timeout = this.timeout) { return this.waitId(this.label(text), {timeout}); }
  waitTextGone(text: string, timeout = this.timeout) {
    return this.byId(this.label(text)).waitForDisplayed({timeout, reverse: true});
  }
  tapText(text: string, timeout = this.timeout) { return this.tap(this.label(text), {timeout}); }
  tapTextWhenEnabled(text: string, timeout = this.timeout) {
    return this.tap(this.label(text), {enabled: true, timeout});
  }

  async tapAt(point: TargetPoint) { this.require('tapAt'); await this.app.tapAt(point); }
  async hideKeyboard() { this.require('hideKeyboard'); await this.app.hideKeyboard(); }
  async terminate() { this.require('terminate'); await this.app.terminate(); }
  async activate() { this.require('activate'); await this.app.activate(); }

  /** Two equal screen samples. This is a read, never a business assertion. */
  async steady({timeout = this.timeout, interval = 250}: Wait & {interval?: number} = {}) {
    this.require('screenDigest');
    if (!Number.isSafeInteger(interval) || interval < 50 || interval > 1_000 || interval >= timeout) throw new Error('9lives: invalid_interval');
    const left = budget(timeout);
    let previous = await this.app.screenDigest({timeoutMs: left()});
    while (left() > interval) {
      await delay(interval);
      const current = await this.app.screenDigest({timeoutMs: left()});
      if (previous === current) return;
      previous = current;
    }
    throw new Error('9lives: screen_unsettled');
  }
}
