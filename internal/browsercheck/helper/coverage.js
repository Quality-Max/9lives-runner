"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.CoverageRecorder = void 0;
class CoverageRecorder {
    requested;
    entries = new Map();
    pageState = { served: false, loaded: false, networkIdle: false };
    constructor(requested) {
        this.requested = requested;
    }
    page(httpStatus, loaded, networkIdle) {
        this.pageState = { served: httpStatus !== undefined && httpStatus < 400, ...(httpStatus === undefined ? {} : { httpStatus }), loaded, networkIdle };
    }
    document(measured) {
        if (measured)
            this.pageState = { ...this.pageState, document: measured };
    }
    /**
     * Run one check if it was requested. A check that throws is incomplete and
     * the others still run; a returned `reason` marks it incomplete as well.
     */
    async run(check, body, excluded) {
        if (!this.requested.has(check))
            return;
        if (excluded) {
            this.entries.set(check, { check, status: 'not_run', reason: excluded });
            return;
        }
        let outcome;
        try {
            outcome = await body();
        }
        catch (error) {
            outcome = { reason: failureReason(error) };
        }
        const reason = outcome?.reason ?? this.pageReason(check);
        this.entries.set(check, { check, status: reason ? 'incomplete' : 'completed', ...outcome, ...(reason ? { reason } : {}) });
    }
    /** Whether the check looked at everything, so an absent finding is really absent. */
    covers(check) {
        const entry = this.entry(check);
        return entry.status === 'completed' && (entry.total === undefined || entry.examined === entry.total);
    }
    result() {
        const checks = Array.from(this.requested, (check) => this.entry(check));
        return { complete: checks.every((entry) => entry.status !== 'incomplete'), page: this.pageState, checks };
    }
    entry(check) {
        return this.entries.get(check) ?? { check, status: this.requested.has(check) ? 'incomplete' : 'not_run', reason: 'the check never started' };
    }
    /** A check of an error page, or of a page that never loaded, did not check the requested page. */
    pageReason(check) {
        const { served, httpStatus, loaded } = this.pageState;
        if (!served)
            return httpStatus === undefined ? 'the page load returned no response' : `the target answered HTTP ${httpStatus}`;
        // The response headers are final before the page loads.
        if (!loaded && check !== 'security_headers')
            return 'the page did not finish loading in 30 seconds';
        return undefined;
    }
}
exports.CoverageRecorder = CoverageRecorder;
/** Name the kind of failure only: an error message can quote page content or URLs. */
function failureReason(error) {
    const name = error instanceof Error ? error.name : '';
    const message = error instanceof Error ? error.message : '';
    if (name === 'TimeoutError')
        return 'the check timed out';
    if (/crashed|has been closed|Target closed/i.test(message))
        return 'the page closed or crashed during the check';
    if (/context was destroyed|navigation/i.test(message))
        return 'the page navigated away during the check';
    return 'the check stopped with an error';
}
