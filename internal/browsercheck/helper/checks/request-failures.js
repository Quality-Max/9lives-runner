"use strict";
Object.defineProperty(exports, "__esModule", { value: true });
exports.OMITTED_REQUESTS_MESSAGE = exports.MAX_FAILED_REQUEST_FINDINGS = void 0;
exports.normalizeRequestUrl = normalizeRequestUrl;
exports.stripUrlQueries = stripUrlQueries;
exports.consoleText = consoleText;
exports.fullConsoleText = fullConsoleText;
exports.correlateFailedRequests = correlateFailedRequests;
exports.failedRequestFindings = failedRequestFindings;
const common_1 = require("../common");
const network_policy_1 = require("../network-policy");
const telemetry_1 = require("./telemetry");
/** Distinct failed requests reported one by one; the rest are counted in one finding. */
exports.MAX_FAILED_REQUEST_FINDINGS = 20;
/** Distinct console texts kept per finding. */
const MAX_CONSOLE_TEXTS = 4;
exports.OMITTED_REQUESTS_MESSAGE = 'More requests failed on this page than are listed individually.';
/** The URL as a comparison key: parsed form, without the fragment and userinfo no request line carries. */
function normalizeRequestUrl(raw) {
    try {
        const url = new URL(raw);
        url.hash = '';
        url.username = '';
        url.password = '';
        return url.toString();
    }
    catch {
        return raw;
    }
}
/**
 * Reduce every absolute URL in a message to scheme, host and path.
 *
 * A quoted URL ends at its closing quote and may contain spaces; any other ends
 * at whitespace. Text glued to the end of a removed query goes with it, which
 * is the safe side when the message does not say where the URL stops.
 */
function stripUrlQueries(text, depth = 0) {
    // Page text can nest schemes thousands of times inside one word.
    if (depth >= 8)
        return '[REDACTED]';
    return text.replace(/(["'`])((?:https?|wss?):\/\/)([\s\S]*?)\1|((?:https?|wss?):\/\/)(\S+)/gi, (_match, quote, quotedScheme, quoted, scheme, bare) => quote ? `${quote}${quotedScheme}${stripUrlRest(quoted, depth + 1)}${quote}` : `${scheme}${stripUrlRest(bare, depth + 1)}`);
}
/** `rest` is what follows a URL's scheme, up to where its quotes or the word end. */
function stripUrlRest(rest, depth) {
    const authority = /^[^\s/?#]*/.exec(rest)[0];
    const url = rest.slice(authority.lastIndexOf('@') + 1);
    const cut = url.search(/[\s?#]/);
    if (cut === -1)
        return stripUrlQueries(url, depth);
    // Whitespace first: the URL is over and what follows is more message.
    return stripUrlQueries(url.slice(0, cut), depth) + (/\s/.test(url[cut]) ? stripUrlQueries(url.slice(cut), depth) : '');
}
/** Console text as a finding may carry it, whether the browser or the page wrote it. */
function consoleText(message) {
    return fullConsoleText(message).slice(0, 1000);
}
/** The same before it is shortened: where the cut falls depends on the length of the host. */
function fullConsoleText(message) {
    return (0, telemetry_1.redactTelemetryPath)(stripUrlQueries(message.text));
}
const SERVED_ERROR = /^Failed to load resource: the server responded with a status of (\d{3})\b/;
const TRANSPORT_ERROR = /^Failed to load resource: (net::\S+)$/;
/** Which request a console message is about, or null when it does not name one. */
function referencedRequest(message) {
    if (!message.fromBrowser)
        return null;
    const status = SERVED_ERROR.exec(message.text)?.[1];
    const failure = TRANSPORT_ERROR.exec(message.text)?.[1];
    if (status || failure) {
        if (!message.location?.url)
            return null;
        const url = normalizeRequestUrl(message.location.url);
        return status ? { kind: 'status', url, status: Number(status) } : { kind: 'failure', url, failure: failure };
    }
    // These are located at the document, so the request is only named in the text.
    const refused = /^Access to .{1,60}? at '([^']+)' .*blocked by CORS policy/.exec(message.text) ??
        /^(?:Loading|Connecting to|Framing|Refused to \w+)\b[^']{0,60}'([^']+)'.* violates the following Content Security Policy directive/.exec(message.text);
    return refused && !/report-only/i.test(message.text) ? { kind: 'policy', url: normalizeRequestUrl(refused[1]) } : null;
}
/**
 * Attach each browser-written console message to the request it is about.
 *
 * Identity is the request object: a message is matched to one request with the
 * same full URL and the same status or error, the nearest one in the capture,
 * and a request takes at most one message of each kind. Two identical requests
 * that both fail therefore stay two failed requests. Resource entries follow the event they describe and
 * policy messages precede it; the other direction is only a fallback, so an
 * entry left over from before the capture cannot displace a real pair. Stale
 * requests take part so that they claim their own late messages, then drop out.
 * A stale message never describes a reported request, except the document's own,
 * which is answered before its load begins.
 */
function correlateFailedRequests(messages, requests) {
    const paired = new Map();
    const urls = new Map(requests.map((request) => [request, normalizeRequestUrl(request.url)]));
    const taken = { status: new Set(), failure: new Set() };
    const matched = new Set();
    const referring = messages.flatMap((message) => {
        const reference = referencedRequest(message);
        return reference ? [{ message, reference }] : [];
    });
    for (const pass of ['expected', 'fallback']) {
        for (const { message, reference } of referring) {
            if (matched.has(message))
                continue;
            const wantsEarlier = (reference.kind !== 'policy') === (pass === 'expected');
            const orderOf = (candidate) => reference.kind === 'status' ? candidate.statusOrder : candidate.failureOrder;
            const candidates = requests.filter((candidate) => {
                if (urls.get(candidate) !== reference.url)
                    return false;
                if (message.stale && !candidate.stale && !((candidate.documentOrder ?? Infinity) < message.order))
                    return false;
                const order = orderOf(candidate);
                if (order === undefined || order < message.order !== wantsEarlier)
                    return false;
                // One request can break several policies, so policy messages may share it.
                if (reference.kind === 'policy')
                    return candidate.failure === 'csp' || /^net::ERR_(?:FAILED|BLOCKED)/.test(candidate.failure ?? '');
                if (taken[reference.kind].has(candidate))
                    return false;
                return reference.kind === 'status' ? candidate.status === reference.status : candidate.failure === reference.failure;
            });
            if (candidates.length === 0)
                continue;
            const distance = (candidate) => Math.abs(orderOf(candidate) - message.order);
            const request = candidates.reduce((nearest, candidate) => (distance(candidate) < distance(nearest) ? candidate : nearest));
            matched.add(message);
            if (reference.kind !== 'policy')
                taken[reference.kind].add(request);
            paired.set(request, [...(paired.get(request) ?? []), consoleText(message)]);
        }
    }
    const failed = [];
    for (const request of requests) {
        if (request.stale)
            continue;
        const texts = paired.get(request) ?? [];
        // An HTTP error nobody reported is left to the checks that ask about it.
        if (request.failureOrder === undefined && texts.length === 0)
            continue;
        failed.push({
            url: request.url,
            method: request.method,
            resourceType: request.resourceType,
            status: request.status,
            failure: request.failureOrder === undefined ? undefined : (request.failure ?? 'unknown error'),
            benign: request.benign,
            console: texts,
        });
    }
    // The console can name a request whose own events were missed, for example
    // one that failed just before the capture began. It is still a failed request.
    const unrelated = [];
    const reference = new Map(referring.map((item) => [item.message, item.reference]));
    for (const message of messages) {
        if (matched.has(message) || message.stale)
            continue;
        const about = reference.get(message);
        if (!about || about.kind === 'policy') {
            unrelated.push(message);
            continue;
        }
        failed.push({
            url: about.url,
            method: requests.find((request) => urls.get(request) === about.url)?.method,
            ...(about.kind === 'status' ? { status: about.status } : { failure: about.failure }),
            console: [consoleText(message)],
        });
    }
    return { failed, unrelated };
}
/**
 * Describe one failed request. `key` separates problems and must not be
 * persisted. `variant` is what the finding itself shows to tell it from another
 * with the same message and URL, so it may take part in the id.
 */
function describe(request, pageUrl) {
    const url = (0, network_policy_1.safeUrlForDisplay)(request.url);
    const texts = Array.from(new Set(request.console)).slice(0, MAX_CONSOLE_TEXTS);
    const observations = [
        ...(request.failure === undefined ? [] : [{ source: 'network', text: request.failure }]),
        ...texts.map((text) => ({ source: 'console', text })),
    ];
    const evidence = { method: request.method, resourceType: request.resourceType, status: request.status, observations };
    const steps = (first) => [`1. Open ${pageUrl}`, '2. Open DevTools → Network', `3. ${first}`]
        .concat(texts.length > 0 ? [`4. Open DevTools → Console and observe: ${texts.join(' · ')}`] : [])
        .join('\n');
    const signature = (0, telemetry_1.identifyTelemetryRequest)(request.url);
    if (signature) {
        const failure = request.failure ?? texts[0] ?? 'unknown error';
        const described = (0, telemetry_1.describeTelemetryFailure)(signature, url, failure);
        return {
            // An SDK puts a timestamp or a sequence number in the query of every
            // event. Its problem is the endpoint and the credential, not the event.
            key: ['telemetry', described.message, url, signature.credential?.value],
            variant: described.evidence.credential,
            finding: {
                ...described,
                evidence: { ...described.evidence, ...evidence },
                repro: steps(`Observe the request to ${url}: ${failure}`),
            },
        };
    }
    // An abort after an HTTP error only says when the page moved on. The error is
    // the problem, and naming it keeps the finding's identity independent of timing.
    const answer = texts.find((text) => SERVED_ERROR.test(text));
    const served = answer !== undefined && (request.failure === undefined || request.failure === 'net::ERR_ABORTED');
    const message = served
        ? `error: ${answer}`
        : `Request failed: ${request.failure ?? 'unknown error'}`;
    // GET goes without saying, and keeps the ids that existing baselines hold.
    const method = request.method === undefined || request.method === 'GET' ? undefined : request.method;
    return {
        variant: method,
        key: [served ? 'console' : 'network', message, normalizeRequestUrl(request.url), request.method],
        finding: {
            severity: texts.length > 0 ? 'high' : 'medium',
            category: served ? 'console' : 'network',
            rule: served ? 'console/http-error' : 'network/request-failed',
            // The status, not the console's sentence: its reason phrase is missing over HTTP/2.
            key: [url, served ? String(request.status) : (request.failure ?? 'unknown error')],
            message,
            url,
            evidence,
            repro: steps(`Observe ${method ? `${method} ` : ''}request to ${url} fails: ${served ? `HTTP ${request.status}` : (request.failure ?? 'unknown error')}`),
            suggestion: served
                ? 'Fix runtime errors and warnings before relying on generated tests.'
                : 'Verify the asset or API route is reachable in the tested environment.',
        },
    };
}
/**
 * One finding per distinct failed request, repeats counted in `occurrences`.
 *
 * A GET request has the ordinary fingerprint as its id. A difference the
 * finding shows, such as another method, is part of the id, so it does not
 * depend on which request failed first or whether the other failed at all.
 * Requests that differ only in what findings hide are numbered: such an id
 * never depends on, or gives a way to guess, a query value, at the price of not
 * saying which of the lookalikes it was.
 */
function failedRequestFindings(failed, pageUrl) {
    const groups = new Map();
    for (const request of failed) {
        const { key, variant, finding } = describe(request, pageUrl);
        const mapKey = JSON.stringify(key);
        const observations = (request.failure === undefined ? 0 : 1) + request.console.length;
        const group = groups.get(mapKey) ?? { finding, variant, observations, requests: 0 };
        // The most completely observed request is the example. It is also the most
        // severe one: the console entry is what raises a failed request to high.
        if (observations > group.observations)
            Object.assign(group, { finding, observations });
        group.requests += 1;
        groups.set(mapKey, group);
    }
    const bySibling = new Map();
    for (const { finding, variant, requests } of groups.values()) {
        if (requests > 1)
            finding.occurrences = requests;
        const plain = (0, common_1.findingFingerprint)(finding);
        const base = variant === undefined ? plain : (0, common_1.findingFingerprint)({ category: finding.category, message: `${plain} ${variant}` });
        const siblings = bySibling.get(base) ?? [];
        siblings.push({ finding, variant });
        bySibling.set(base, siblings);
    }
    const findings = [];
    for (const [base, siblings] of bySibling) {
        siblings.forEach(({ finding, variant }, index) => {
            // Only the legacy ID needs the arrival index. Instance keys retain
            // case, and withInstances numbers otherwise indistinguishable keys.
            finding.key = [...(finding.key ?? []), variant];
            finding.id = index === 0 ? base : (0, common_1.findingFingerprint)({ category: finding.category, message: `${base} request ${index + 1}` });
            if (siblings.length > 1) {
                const step = (finding.repro ?? '').split('\n').length + 1;
                finding.repro = `${finding.repro}\n${step}. This is request ${index + 1} of ${siblings.length} different ones shown with this URL. They differ in the query string or in a credential, which are not shown.`;
            }
            findings.push(finding);
        });
    }
    if (findings.length <= exports.MAX_FAILED_REQUEST_FINDINGS)
        return findings;
    // Choose by severity and id, not arrival, so two runs list the same requests.
    findings.sort((a, b) => common_1.SEVERITY_RANK[a.severity] - common_1.SEVERITY_RANK[b.severity] || a.id.localeCompare(b.id));
    const omitted = findings.slice(exports.MAX_FAILED_REQUEST_FINDINGS);
    return [
        ...findings.slice(0, exports.MAX_FAILED_REQUEST_FINDINGS),
        {
            severity: omitted[0].severity,
            category: 'network',
            rule: 'network/more-failed-requests',
            message: exports.OMITTED_REQUESTS_MESSAGE,
            occurrences: omitted.reduce((sum, finding) => sum + (finding.occurrences ?? 1), 0),
            repro: `1. Open ${pageUrl}\n2. Open DevTools → Network\n3. Filter for failed requests`,
            suggestion: 'Fix the listed requests first, then rescan to see the remaining ones.',
        },
    ];
}
