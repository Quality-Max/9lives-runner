import { Guide, metadataFor, Sample } from '../../guide';

const topic = {
  path: '/compare/maestro',
  title: '9lives vs Maestro for mobile UI testing',
  heading: 'Should I write mobile checks in TypeScript or YAML?',
  description: 'Compare a Maestro YAML flow with a 9lives TypeScript assertion. See how each can check the visible song title after a player starts.',
};
export const metadata = metadataFor(topic);

export default function Maestro() {
  return <Guide topic={topic}>
    <p><a href="https://docs.maestro.dev/">Maestro</a> lets you describe UI flows in YAML. 9lives uses TypeScript fixtures in Playwright Test. Choose the format your team can maintain and review alongside the rest of its tests.</p>
    <h2>What does each check prove?</h2>
    <p>Suppose a music player has already started playback. If the track list is still visible, a text-only check could match the wrong row. This illustrative Maestro step uses a <a href="https://docs.maestro.dev/api-reference/selectors">combined selector</a> for the title and ID.</p>
    <Sample label="Maestro · illustrative flow step">{`- assertVisible:
    id: "now-playing-title"
    text: "Last light"`}</Sample>
    <p>The <a href="/mosaicast">9lives Mosaicast example</a> scopes the check to a specific control. The app must expose that identifier.</p>
    <Sample label="9lives · TypeScript assertion">{`await app.getByTestId('now-playing-title').toHaveText('Last light');`}</Sample>
    <p>In either tool, scope the assertion to the player. A title check verifies the displayed track. It cannot verify the audio itself.</p>
    <h2>How should I evaluate a switch?</h2>
    <p>Keep a working YAML flow as a baseline. Try a <a href="/playwright-mobile-testing">shared TypeScript scenario</a> on one healthy build and one with an incorrect title. Compare the work to set up devices, the failures reported and the readability of the checks. The 9lives native drivers are experimental. We have no head-to-head Maestro timing result here.</p>
  </Guide>;
}
