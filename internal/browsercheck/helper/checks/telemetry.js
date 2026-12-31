"use strict";
/**
 * Recognise the request shapes that telemetry and analytics SDKs use for their
 * own transport.
 *
 * A stubbed-but-still-initialized SDK is a common test-environment failure mode:
 * given a placeholder DSN or token the SDK treats the credential as present,
 * initializes for real, and fires doomed requests on every page load. The scan
 * saw those as anonymous console errors and request failures and suggested
 * "fix runtime errors", which sends the reader into the application source for
 * something the request itself already identifies — `/api/0/envelope/` with
 * `sentry_key=stub` is not ambiguous.
 *
 * Matching is on path and query shape rather than hostname, because these
 * requests are frequently sent to a self-hosted, proxied, or stubbed origin:
 * in the session that motivated this, Sentry envelopes went to `localhost` and
 * PostHog config to the application's own port.
 *
 * Deliberately small and hand-maintained, like the tracker host list. It labels
 * observed requests; it never blocks them.
 *
 * Last reviewed: 2026-08-27.
 */
Object.defineProperty(exports, "__esModule", { value: true });
exports.isPlaceholderCredential = isPlaceholderCredential;
exports.redactTelemetryPath = redactTelemetryPath;
exports.identifyTelemetryRequest = identifyTelemetryRequest;
exports.describeTelemetryFailure = describeTelemetryFailure;
const MATCHERS = [
    {
        name: 'Sentry',
        // The envelope endpoint is the SDK's transport: /api/<project>/envelope/.
        // `sentry_key` alone is enough on its own for tunnelled or proxied setups.
        match: (path, params) => /\/api\/\d+\/envelope\/?$/.test(path)
            ? `${path} (Sentry envelope endpoint)`
            : params.has('sentry_key')
                ? 'sentry_key query parameter'
                : /\/api\/\d+\/(store|security)\/?$/.test(path)
                    ? `${path} (Sentry store endpoint)`
                    : null,
        credential: (_path, params) => {
            const value = params.get('sentry_key');
            return value ? { param: 'sentry_key', value } : undefined;
        },
    },
    {
        name: 'PostHog',
        // posthog-js fetches remote config from /array/<token>/config.js and posts
        // events to /e/, /i/v0/e/ or /decide/. A reverse-proxy prefix such as
        // /ingest is the documented deployment, so anchor on the tail, not the root.
        match: (path) => {
            const array = /\/array\/([^/]+)\/config(?:\.js)?$/.exec(path);
            if (array)
                return `${path} (PostHog remote config)`;
            if (/\/(?:i\/v0\/)?e\/?$/.test(path))
                return `${path} (PostHog event capture)`;
            if (/\/decide\/?$/.test(path))
                return `${path} (PostHog feature-flag decide)`;
            return null;
        },
        credential: (path, params) => {
            const array = /\/array\/([^/]+)\/config(?:\.js)?$/.exec(path);
            if (array) {
                // A malformed escape still identifies the same kind of endpoint.
                // Keep its opaque segment for grouping only.
                let value = array[1];
                try {
                    value = decodeURIComponent(value);
                }
                catch { /* use the encoded form */ }
                return { param: 'project token', value };
            }
            const token = params.get('token') || params.get('api_key');
            return token ? { param: 'token', value: token } : undefined;
        },
    },
    {
        name: 'Google Analytics',
        match: (path, params) => /\/(?:g|j|r)?\/?collect$/.test(path) || (path.endsWith('/collect') && params.has('tid'))
            ? `${path} (Measurement Protocol collect)`
            : null,
        credential: (_path, params) => {
            const value = params.get('tid');
            return value ? { param: 'tid', value } : undefined;
        },
    },
    {
        name: 'Datadog RUM',
        match: (path) => (/\/api\/v2\/rum$/.test(path) ? `${path} (Datadog RUM intake)` : null),
        credential: (_path, params) => {
            const value = params.get('dd-api-key');
            return value ? { param: 'dd-api-key', value } : undefined;
        },
    },
    {
        name: 'Amplitude',
        match: (path) => (/\/2\/httpapi$/.test(path) || /\/batch$/.test(path) ? `${path} (Amplitude HTTP API)` : null),
    },
    {
        name: 'Mixpanel',
        match: (path) => (/\/(track|engage)\/?$/.test(path) ? `${path} (Mixpanel track endpoint)` : null),
    },
];
/**
 * Words that mark a credential as scaffolding rather than a real key.
 *
 * Matched against the value's alphanumeric segments, so `sentry_key=stub` and
 * `stub_posthog_token_disabled_for_e2e_0000` both hit while a real key that
 * merely contains these letters does not.
 */
const PLACEHOLDER_WORDS = new Set([
    'stub',
    'stubbed',
    'placeholder',
    'dummy',
    'fake',
    'example',
    'sample',
    'changeme',
    'todo',
    'disabled',
    'notset',
    'unset',
    'none',
    'null',
    'undefined',
    'test',
    'testing',
    'e2e',
    'xxx',
    'xxxx',
]);
/** True when a credential value reads as a placeholder rather than a real key. */
function isPlaceholderCredential(value) {
    const trimmed = value.trim();
    if (!trimmed)
        return false;
    if (/^[0x-]+$/i.test(trimmed))
        return true;
    return trimmed
        .toLowerCase()
        .split(/[^a-z0-9]+/)
        .some((segment) => PLACEHOLDER_WORDS.has(segment));
}
/**
 * May this credential be quoted in a finding?
 *
 * Only a fixed placeholder on its own can be shown. A word like `test` can
 * occur inside an arbitrary value, even a short one.
 */
function isQuotable(value) {
    return PLACEHOLDER_WORDS.has(value);
}
/**
 * Remove the credentials that telemetry SDKs put in a URL path, where dropping
 * the query does not reach them: posthog-js loads /array/<token>/config.js.
 * Accepts a URL, a path or text that contains one.
 */
function redactTelemetryPath(text) {
    return text.replace(/(\/array\/)([^/\s'"`<>]+)(?=\/config\b)/g, (match, prefix, token) => isQuotable(token) ? match : `${prefix}[REDACTED]`);
}
/** Identify a telemetry transport request, or null when the URL is not one. */
function identifyTelemetryRequest(rawUrl) {
    let url;
    try {
        url = new URL(rawUrl);
    }
    catch {
        return null;
    }
    const path = url.pathname.replace(/\/+$/, '') || '/';
    for (const matcher of MATCHERS) {
        const fingerprint = matcher.match(path, url.searchParams);
        if (!fingerprint)
            continue;
        const credential = matcher.credential?.(path, url.searchParams);
        return {
            name: matcher.name,
            fingerprint,
            credential,
            placeholderCredential: credential ? isPlaceholderCredential(credential.value) : false,
        };
    }
    return null;
}
/**
 * Describe a failing telemetry request in terms of the SDK and its fix.
 *
 * `displayUrl` is the redacted URL for the finding; `failure` is the transport
 * error or console text that brought it to attention.
 */
function describeTelemetryFailure(signature, displayUrl, failure) {
    const credential = signature.credential;
    const quoted = credential
        ? `${credential.param}=${isQuotable(credential.value) ? credential.value : '[REDACTED]'}`
        : undefined;
    return {
        severity: 'medium',
        category: 'telemetry',
        message: signature.placeholderCredential
            ? `${signature.name} is initialized with a placeholder credential and its requests fail.`
            : `${signature.name} telemetry requests fail on this page.`,
        url: displayUrl,
        evidence: { fingerprint: redactTelemetryPath(signature.fingerprint), credential: quoted, failure },
        suggestion: signature.placeholderCredential
            ? `A placeholder credential${quoted ? ` (\`${quoted}\`)` : ''} still counts as present, so the SDK initializes and fires doomed requests on every page load. In test environments prefer an empty DSN/token, which these SDKs treat as disabled, over a fake-but-present value.`
            : `Confirm the ${signature.name} endpoint is reachable in this environment, or disable the SDK with an empty DSN/token so it does not initialize and retry on every page load.`,
    };
}
