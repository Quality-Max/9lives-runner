# Port a WebdriverIO flow to 9lives

`NativeSteps` is an experimental adapter for a subset of WebdriverIO-style
steps. Use it inside a [target test](targets.md). The existing `app` fixture
owns the session and records the actions. You can keep a helper's familiar
method calls and move one flow at a time. No Appium server or WebdriverIO
dependency is required.

## Run a shared helper

Suppose an existing transfer helper addresses the amount by accessibility
ID and clicks Send. Give each reviewed selector an explicit destination.
Configure labels once on the [native driver](device-protocol.md). The adapter
looks them up in the active session. Passing a second map to the adapter fails
before any action.

```ts
import {createTargetTest} from '@9l/playwright';
import {nativeIOSTargetDriver} from '@9l/playwright/ios';
import {NativeSteps} from '@9l/playwright/native-steps';

// iosOptions comes from your existing Simulator setup.
const buttonLabels = {transferButton: 'Send'};
const test = createTargetTest({
  native: target => nativeIOSTargetDriver({...iosOptions, appId: target.appId, buttonLabels}),
});

async function transfer(steps: NativeSteps) {
  const amount = await steps.driver.$('~amount');
  await amount.setValue('5');
  await steps.tapTextWhenEnabled('Send');
}

test('sends the entered amount', async ({app}) => {
  await app.open({timeoutMs: 600_000});
  const steps = new NativeSteps(app, {selectors: {'~amount': 'amount'}});
  await transfer(steps);
  await app.getByTestId('receipt').toHaveText('Sent $5');
});
```

See the tested [Android](../testdata/sdk/android/agent.spec.ts) and
[iOS](../testdata/sdk/ios/agent.spec.ts) examples. Each uses a different
button label and checks the final receipt. Match the accessibility label
exactly, including case. The Android fixture exposes `SEND SYNTHETIC TRANSFER`
while the iOS button exposes `Send`. Both include a deliberately
incorrect build to prove that the assertion catches the defect.

## Supported calls

| Call | Behavior |
| --- | --- |
| `driver.$('id=amount')`, `byId('amount')` | Return a lazy element. Each operation looks up the control again. |
| `driver.$('~amount')` | Resolve an exact string from `selectors`. Other legacy selectors also require explicit mappings. |
| `click()`, `setValue(value)`, `getText()`, `isDisplayed()` | Tap once, replace text, read text or query visibility. |
| `waitForDisplayed({timeout, reverse})` | Assert visibility or, with `reverse: true`, absence or hidden state. |
| `waitId(id, {timeout, enabled, checked})` | Require visibility and all requested flags in one observation. |
| `tap(id, options)`, `type(id, value, {submit, timeout})` | Use a recorded tap or fill. For a conditional tap the native agent rechecks the flags immediately before input. Return submission requires driver support. |
| `isVisible(id)` | Observe once. Absence returns false. Ambiguous IDs fail. |
| `waitText`, `waitTextGone`, `tapText`, `tapTextWhenEnabled` | Use an exact string registered in `buttonLabels` or `textLabels`. Each accepts an optional second timeout in milliseconds. |
| `driver.getWindowSize()`, `driver.back()`, `tapAt({x, y})` | Use the corresponding target operation when available. |
| `driver.execute('mobile: clickGesture', {x, y})` | Tap at integer coordinates in the reported viewport. |
| `activate()`, `terminate()`, `hideKeyboard()` | Require the selected driver to implement the operation. |
| `supports(name)`, `steady({timeout, interval})` | Check app operation support or wait for consecutive equal screen digests. |

Timeouts use milliseconds. The adapter's lookup and input timeout defaults to
15,000 and accepts 1 through 60,000. Lifecycle and coordinate calls keep
the SDK's own defaults. A compound wait shares one budget. Only observations
repeat. The adapter never retries an input.

## Conditional input

Reinstall the native agent for each platform you use after upgrading the CLI
and SDK together. Conditional waits and taps need the new agent commands.
Ordinary ID clicks still work on drivers without those commands.

```ts
await steps.tap('consent', {enabled: true, checked: false});
await steps.waitId('consent', {checked: true});
```

The wait samples one visible control at a time. A conditional tap waits for a
match, then the agent resolves the control again and checks its state in the
tap command. A mismatch fails the action. There is no fallback to a plain tap.
A tap with `enabled: false` is invalid. For `checked`, use an Android checkable
control or an iOS switch. Target the actual clickable node on Android. A
guarded tap cannot follow a wrapper ID to a different descendant.

The final read and operating system input are separate. The app can still
change between them. Assert the outcome of the action in your test.

## Migration boundaries

- The adapter does not start a WebDriver session. Arbitrary selector evaluation,
  XPath, `$$`, webviews, device shell commands and project-specific helpers
  are outside this API. Use reviewed mappings, including for `~` selectors.
  A mapped selector always means its destination ID. Use opaque IDs because
  they can appear in receipts. Keep input values and screen labels private.
- Exact labels must be unique across both maps. Native aliases support a
  subset of control actions. Use test IDs for editable fields and text reads.
  An unmapped selector or label fails before device input.
- Check `steps.supports('screenDigest')` after opening the app. Only call
  `await steps.steady()` on screens expected to stop changing. The default
  interval is 250 ms, configurable from 50 to 1,000 ms. A clock, cursor or
  animation may prevent a match. Keep the final business assertion in the spec.
  Digest and visibility queries contribute no assertions. Explicit visibility
  waits and state checks do contribute assertions.
