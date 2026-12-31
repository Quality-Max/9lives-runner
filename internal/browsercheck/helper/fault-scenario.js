"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.FaultInjector = void 0;
exports.sampleUrl = sampleUrl;
exports.isMet = isMet;
exports.runFaultScenario = runFaultScenario;
const common_1 = require("./common");
const network_policy_1 = require("./network-policy");
const redact_1 = require("./redact");
const settle_1 = require("./settle");
const READ_TIMEOUT_MS = 1_000;
const MAX_SAMPLES = 20;
const MAX_URL_LENGTH = 512;
/** What a sample can say about a request; Go accepts no other. A type not listed here is reported as other. */
const RESOURCE_TYPES = new Set([
    'stylesheet', 'image', 'media', 'font', 'script', 'texttrack', 'xhr', 'fetch', 'eventsource', 'manifest', 'beacon', 'ping', 'cspreport', 'other',
]);
/**
 * The URL of a request without its query and credentials. Go derives the same
 * text from the declared fault (internal/faults/sample.go) and refuses another;
 * testdata/faults/sample-urls.json holds both to it.
 */
function sampleUrl(raw) {
    // safeUrlForDisplay treats a placeholder token such as "stub" differently. With
    // the prefix no token is one, so all are redacted alike.
    const url = (0, network_policy_1.safeUrlForDisplay)(raw.replace(/(\/array\/)(?=[^/\s'"`<>]+\/config\b)/g, '$1-'));
    return (0, redact_1.redactSensitiveText)(url).slice(0, MAX_URL_LENGTH);
}
/** Injects one fault into the requests that match it, after the network policy permitted them. */
class FaultInjector {
    fault;
    origin;
    requests = { matched: 0, injected: 0, passedThrough: 0, afterLift: 0, samples: [] };
    started = 0;
    lifted = false;
    stop;
    stopped = new Promise((resolve) => (this.stop = resolve));
    first;
    applied = new Promise((resolve) => (this.first = resolve));
    constructor(fault, origin) {
        this.fault = fault;
        this.origin = origin;
    }
    intercept = async (route) => {
        const request = route.request();
        if (!this.matches(request))
            return false;
        this.requests.matched += 1;
        const sample = {
            method: request.method(),
            url: sampleUrl(request.url()),
            resourceType: RESOURCE_TYPES.has(request.resourceType()) ? request.resourceType() : 'other',
            outcome: 'unfinished',
        };
        if (this.requests.samples.length < MAX_SAMPLES)
            this.requests.samples.push(sample);
        if (this.lifted) {
            this.requests.afterLift += 1;
            sample.outcome = 'after_lift';
            return false;
        }
        if (this.fault.times !== undefined && this.started >= this.fault.times) {
            this.requests.passedThrough += 1;
            sample.outcome = 'passed_through';
            return false;
        }
        this.started += 1;
        const handled = await this.inject(route, () => {
            this.requests.injected += 1;
            sample.outcome = 'injected';
            this.first();
        });
        return handled;
    };
    /** Requests from here on reach the server, which is what a recovery needs. */
    lift() {
        this.lifted = true;
    }
    /** Ends held requests without touching them; the browser is about to close. */
    close() {
        this.stop();
    }
    async waitForInjection(timeoutMs) {
        let timer;
        const timeout = new Promise((resolve) => (timer = setTimeout(resolve, timeoutMs)));
        await Promise.race([this.applied, timeout]);
        clearTimeout(timer);
        return this.requests.injected > 0;
    }
    /** Documents are never replaced: without the page there is no recovery to observe. */
    matches(request) {
        if (request.isNavigationRequest() || request.method() !== this.fault.method)
            return false;
        const url = new URL(request.url());
        if (url.origin !== (this.fault.origin ?? this.origin))
            return false;
        const { path } = this.fault;
        return path.endsWith('*') ? url.pathname.startsWith(path.slice(0, -1)) : url.pathname === path;
    }
    /** Counts an injection only once the browser accepted it. Never throws: the caller would abort the route. */
    async inject(route, applied) {
        try {
            switch (this.fault.kind) {
                case 'status':
                    await route.fulfill({ status: this.fault.status, contentType: 'application/json', body: '{}' });
                    break;
                case 'empty':
                    await route.fulfill({ status: 200, contentType: 'application/json', body: this.fault.body ?? '' });
                    break;
                case 'abort':
                    await route.abort('failed');
                    break;
                case 'delay':
                    return await this.delay(route, applied);
            }
            applied();
        }
        catch {
            await route.abort('failed').catch(() => undefined);
        }
        return true;
    }
    /**
     * Holds the request, then lets it reach the server. A page that gives up
     * earlier, with its own timeout, has met the delay too.
     */
    async delay(route, applied) {
        const request = route.request();
        const page = request.frame().page();
        let gaveUp;
        const abandoned = new Promise((resolve) => (gaveUp = () => resolve('abandoned')));
        const onFailed = (failed) => {
            if (failed === request)
                gaveUp();
        };
        page.on('requestfailed', onFailed);
        let timer;
        const held = new Promise((resolve) => (timer = setTimeout(() => resolve('held'), this.fault.delayMs)));
        const outcome = await Promise.race([held, abandoned, this.stopped.then(() => 'stopped')]);
        clearTimeout(timer);
        page.off('requestfailed', onFailed);
        if (outcome === 'stopped')
            return true;
        if (outcome === 'held')
            await route.continue();
        else
            await route.abort('failed').catch(() => undefined);
        applied();
        return true;
    }
}
exports.FaultInjector = FaultInjector;
function locate(page, target) {
    if (target.role !== undefined) {
        return page.getByRole(target.role, target.name === undefined ? {} : { name: target.name, exact: true });
    }
    if (target.label !== undefined)
        return page.getByLabel(target.label, { exact: true });
    if (target.testId !== undefined)
        return page.getByTestId(target.testId);
    return page.getByText(target.text ?? '', { exact: true });
}
const collapse = (value) => value.replace(/\s+/g, ' ').trim();
async function observe(page, expectation) {
    try {
        const all = locate(page, expectation.target);
        const count = await all.count();
        if (count === 0)
            return 'absent';
        if (count > 1) {
            if (expectation.state !== 'hidden' || count > MAX_SAMPLES)
                return 'ambiguous';
            for (let index = 0; index < count; index += 1) {
                if (await all.nth(index).isVisible())
                    return 'visible';
            }
            return 'hidden';
        }
        if (!(await all.isVisible()))
            return 'hidden';
        const read = { timeout: READ_TIMEOUT_MS };
        switch (expectation.state) {
            case 'visible':
            case 'hidden':
                return 'visible';
            case 'enabled':
            case 'disabled':
                return (await all.isEnabled(read)) ? 'enabled' : 'disabled';
            case 'value':
                return (await all.inputValue(read)) === expectation.value ? 'matches' : 'differs';
            case 'text':
                return collapse((await all.textContent(read)) ?? '').includes(collapse(expectation.value ?? '')) ? 'matches' : 'differs';
        }
    }
    catch {
        return 'unreadable';
    }
}
function isMet(state, observed) {
    if (state === 'hidden')
        return observed === 'hidden' || observed === 'absent';
    if (state === 'value' || state === 'text')
        return observed === 'matches';
    return observed === state;
}
/** Reads the group together until it held, or its time ran out. */
async function check(page, expectations, timeoutMs) {
    const { stability, last } = await (0, settle_1.settle)(() => Promise.all(expectations.map((expectation) => observe(page, expectation))), (seen) => expectations.every((expectation, index) => isMet(expectation.state, seen[index])), timeoutMs);
    return { stability, observed: last ?? expectations.map(() => 'unreadable') };
}
/** Performs the steps in order and returns how many completed. */
async function perform(page, steps, timeout) {
    for (const [index, step] of steps.entries()) {
        try {
            const target = locate(page, step.target);
            if (step.action === 'fill')
                await target.fill(step.value ?? '', { timeout });
            else
                await target.click({ timeout });
        }
        catch {
            return index;
        }
    }
    return steps.length;
}
/** A copy: a held request can still end while the browser closes. */
const snapshot = (evidence) => structuredClone(evidence);
async function runFaultScenario(args) {
    const injector = new FaultInjector(args.fault, new URL(args.url).origin);
    const evidence = {
        page: {},
        stepsCompleted: 0,
        requests: injector.requests,
        observed: [],
        notes: { pageErrors: 0, noText: false },
    };
    const { viewport } = (0, common_1.browserContextOptions)(args.viewport ?? common_1.DEFAULT_VIEWPORT);
    return await (0, common_1.withPage)({ url: args.url, viewport, allowPrivateNetwork: args.allowPrivateNetwork, intercept: injector.intercept }, async (page, _browser, _load, response) => {
        page.on('pageerror', () => (evidence.notes.pageErrors += 1));
        try {
            if (response)
                evidence.page.httpStatus = response.status();
            if (!response?.ok())
                return snapshot({ ...evidence, stopped: 'page_not_served' });
            evidence.stepsCompleted = await perform(page, args.steps, args.timeoutMs);
            if (evidence.stepsCompleted < args.steps.length)
                return snapshot({ ...evidence, stopped: 'step_failed' });
            if (!(await injector.waitForInjection(args.timeoutMs + (args.fault.delayMs ?? 0)))) {
                return snapshot({ ...evidence, stopped: 'no_match' });
            }
            Object.assign(evidence, await check(page, args.expect, args.timeoutMs));
            evidence.notes.noText = await page
                .locator('body')
                .innerText({ timeout: READ_TIMEOUT_MS })
                .then((text) => text.trim() === '', () => false);
            // Recovering from a state that was not the declared one proves nothing.
            if (!args.recovery || evidence.stability !== 'held')
                return snapshot(evidence);
            injector.lift();
            evidence.recovery = { stepsCompleted: await perform(page, args.recovery.steps, args.timeoutMs), observed: [] };
            if (evidence.recovery.stepsCompleted < args.recovery.steps.length) {
                return snapshot({ ...evidence, stopped: 'recovery_step_failed' });
            }
            Object.assign(evidence.recovery, await check(page, args.recovery.expect, args.timeoutMs));
            return snapshot(evidence);
        }
        finally {
            injector.close();
        }
    });
}
