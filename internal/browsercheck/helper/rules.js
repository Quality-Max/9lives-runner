"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.RULES = void 0;
/**
 * The kind of problem a finding reports, `<category>/<name>`.
 *
 * A rule is the same on every page and in every release, while a finding's `id`
 * names one instance of it. Reports group and filter by rule (it is the SARIF
 * `ruleId`), so never rename one or give it another meaning. The titles are in
 * internal/report/scanresult/rules.go, and a Go test compares the two lists.
 */
exports.RULES = [
    'console/error',
    'console/warning',
    'console/http-error',
    'network/request-failed',
    'network/aborted-by-page',
    'network/more-failed-requests',
    'telemetry/placeholder-credential',
    'telemetry/request-failed',
    'links/http-error',
    'links/no-answer',
    'links/not-requested',
    'accessibility/image-alt',
    'accessibility/control-label',
    'accessibility/keyboard-access',
    'accessibility/accessible-name',
    'accessibility/single-h1',
    'performance/largest-contentful-paint',
    'performance/cumulative-layout-shift',
    'performance/time-to-first-byte',
    'performance/first-contentful-paint',
    'seo/title',
    'seo/meta-description',
    'security_headers/content-security-policy',
    'security_headers/strict-transport-security',
    'security_headers/strict-transport-security-not-applicable',
    'security_headers/x-content-type-options',
    'security_headers/referrer-policy',
    'cookies/samesite-none-without-secure',
    'cookies/missing-secure',
    'cookies/session-cookie-readable',
    'cookies/missing-httponly',
    'cookies/missing-samesite',
    'cookies/third-party-cookie',
    'cookies/third-party-tracker',
    'cookies/tracker-before-consent',
    'mixed_content/not-applicable',
    'mixed_content/active',
    'mixed_content/passive',
    'mixed_content/form-action',
    'weight/total-bytes',
    'weight/request-count',
    'weight/render-blocking',
    'weight/large-image',
    'weight/large-script',
    'weight/uncompressed',
    'weight/third-party-origin',
];
