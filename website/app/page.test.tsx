// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, expect, it } from 'vitest';
import Home from './page';
afterEach(cleanup);

it('uses locally served official branding in both header and footer', () => {
  render(<Home />);
  const links = screen.getAllByRole('link', { name: 'QualityMax home' });
  expect(links).toHaveLength(2);
  expect(links.every(link => link.getAttribute('href') === 'https://qualitymax.io')).toBe(true);
  expect(screen.getAllByRole('img', { name: 'QualityMax' }).every(img => img.getAttribute('src') === '/brand/logo-wordmark-white.svg')).toBe(true);
});
it('introduces the framework and keeps recorded evidence and limits accessible', () => {
  render(<Home />);
  expect(screen.getByRole('heading', { level: 1 }).textContent).toBe('One TypeScript test for web, Android and iOS.');
  const hero = document.querySelector('.hero')!;
  expect(hero.textContent).toContain('coding agent');
  expect(hero.textContent).toContain('Get structured results your AI agents can act on.');
  expect(hero.textContent).toContain('Native mobile — Experimental');
  expect(screen.getByRole('link', { name: 'Android emulators and iOS Simulator' }).getAttribute('href'))
    .toBe('https://docs.9lives.run/docs/compatibility');
  expect([...hero.querySelectorAll('.actions a')].map(link => link.getAttribute('href')))
    .toEqual(['/transfer-demo', 'https://docs.9lives.run/docs/agent-setup', '#start']);
  const outcomes = screen.getByLabelText('How an agent reads the transfer result');
  expect([...outcomes.querySelectorAll('dt')].map(label => label.textContent)).toEqual(['passed', 'failed', 'incomplete']);
  expect(outcomes.textContent).toContain('A required report is missing');
  for (const name of ['Docs', 'Read the docs', 'Documentation']) {
    expect(screen.getByRole('link', { name }).getAttribute('href')).toBe('https://docs.9lives.run/');
  }
  expect(screen.getByRole('link', { name: 'Research' }).getAttribute('href')).toBe('/research');
  expect(screen.getByRole('link', { name: /inspect a real test run/i }).getAttribute('href')).toBe('/demo.html#proof');
  expect(screen.getByRole('link', { name: /play the great little hunt/i }).getAttribute('href')).toBe('/hunt.html');
  for (const chapter of ['locator', 'coverage', 'flow', 'live', 'proof']) {
    expect(screen.getAllByRole('link').some(link => link.getAttribute('href') === `/demo.html#${chapter}`)).toBe(true);
  }
  expect(screen.getByText(/Seven Chromium executions on a synthetic profile app/).textContent).toContain('does not run an agent');
  expect(screen.getByText(/None establishes full requirement coverage/)).toBeTruthy();
  expect(screen.getByText('Experimental')).toBeTruthy();
  expect(screen.getByText('Planned')).toBeTruthy();
});
it('starts with ordinary Playwright execution and keeps optional paths clear', () => {
  render(<Home />);
  for (const command of ['curl -fsSL https://9lives.run/install.sh | sh', 'export PATH="$HOME/.local/share/9lives-runner/bin:$PATH"', '9l run tests/checkout.spec.ts --timeout 2m --attempts 1 --format json', 'codex mcp add 9lives -- 9l mcp', 'claude mcp add 9lives -- 9l mcp', 'uv tool install 9lives']) {
    expect(screen.getByText(command)).toBeTruthy();
  }
  expect(screen.getByText(/The SDK is optional/)).toBeTruthy();
  expect(screen.getByText(/goal completion is unverified/)).toBeTruthy();
  expect(screen.getAllByRole('link', { name: 'Quickstart' }).every(link => link.getAttribute('href') === 'https://docs.9lives.run/docs/quickstart')).toBe(true);
  expect(screen.getByRole('link', { name: 'Runnable example' }).getAttribute('href')).toBe('https://github.com/Quality-Max/9lives-runner/blob/main/demo/first-run/README.md');
  expect(screen.getByRole('link', { name: 'Read the migration guide' }).getAttribute('href')).toContain('MIGRATING_TO_GO.md');
});
it('retains nine page checks, legal information, and ecosystem references', () => {
  render(<Home />);
  for (const name of ['console', 'links', 'accessibility', 'performance', 'seo', 'security_headers', 'cookies', 'mixed_content', 'weight']) {
    expect(screen.getByRole('heading', { name })).toBeTruthy();
  }
  for (const name of ['AI in QA — Issue #18', 'awesome-python-testing', 'Imprint / Impressum', 'Privacy / Datenschutz', 'Terms / Nutzungsbedingungen']) {
    expect(screen.getByRole('link', { name })).toBeTruthy();
  }
  expect(screen.getByText(/INP is not measured/)).toBeTruthy();
});

it('pairs each transfer run with playback options, a text summary and agent instructions', () => {
  render(<Home />);
  for (const name of ['native', 'defect']) {
    const video = document.querySelector(`video[poster^="/transfer/${name}."]`) as HTMLVideoElement;
    expect(video.controls).toBe(true);
    expect(video.autoplay).toBe(false);
    expect(video.preload).toBe('none');
    expect([...video.querySelectorAll('source')].map(source => source.getAttribute('src')))
      .toEqual([`/transfer/${name}.webm`, `/transfer/${name}.mp4`]);
    const caption = document.getElementById(video.getAttribute('aria-describedby')!);
    expect(caption?.textContent).toContain(name === 'native' ? 'simulated $5 transfer' : 'All three text checks fail');
  }
  const demo = document.querySelector('.hero video') as HTMLVideoElement;
  expect(demo.muted).toBe(false);
  expect(demo.querySelector('track[kind="captions"][srclang="en"]')?.getAttribute('src')).toBe('/transfer/native.en.vtt');
  expect(screen.getByRole('link', {name: /Watch on YouTube/}).getAttribute('href')).toBe('https://youtu.be/w33YLAvL3wc');
  expect(screen.getByRole('link', {name: /Compare the passing run/}).getAttribute('href')).toBe('/transfer/healthy.mp4');
  expect(screen.getByText(/pass the receipt check/)).toBeTruthy();
  for (const command of ['install android', 'install ios', 'list', 'doctor']) {
    expect(screen.getByText(`9l driver ${command}`)).toBeTruthy();
  }
  const instructions = screen.getByText('How agents run mobile tests').parentElement?.textContent;
  expect(instructions).toContain('If MCP lists target on run_test, call it once per project');
  expect(instructions).toContain('Otherwise use 9l run --sdk --target');
});

it('offers a user-initiated Android recording and explains the timing boundary', () => {
  render(<Home />);
  const video = screen.getByLabelText('Four Android test runs at real speed') as HTMLVideoElement;
  expect(video.controls && video.playsInline && !video.autoplay).toBe(true);
  expect(video.preload).toBe('none');
  expect([...video.querySelectorAll('source')].map(source => source.getAttribute('src')))
    .toEqual(['/android/real-time.webm', '/android/real-time.mp4']);
  expect(video.querySelector('track[srclang="en"]')?.getAttribute('src')).toBe('/android/real-time.en.vtt');
  expect(video.closest('#android-demo')?.textContent).toContain('Recording began after setup');
  expect(screen.getByRole('link', {name: /Android demo on YouTube/}).getAttribute('href')).toBe('https://youtube.com/shorts/1byQEvxdytQ');
});

it('connects the simplified TypeScript to both recorded outcomes and the full source', () => {
  render(<Home />);
  expect(screen.getByRole('link', {name: /Full spec/}).getAttribute('href')).toContain('demo/transfer/transfer.spec.ts');
  expect(document.querySelector('.spec-source pre')?.textContent).toContain("await receipt.toHaveText('Sent $5');");
  expect(screen.getByRole('radio', {name:'Passing builds'}).matches(':checked')).toBe(true);
  expect(screen.getByText('Sent $6 to Ada')).toBeTruthy();
  expect(screen.getByText('Sent $999')).toBeTruthy();
});

it('shows only paired results in the Research preview', () => {
  render(<Home />);
  const chart = screen.getByRole('region', {name: /compare with Appium/});
  for (const value of ['100 of 100', '100/100', '6.53 s', '11.99 s']) expect(chart.textContent).toContain(value);
  expect(chart.textContent).not.toContain('6.64 s');
  expect(chart.querySelector('a')?.getAttribute('href')).toBe('/research/android-visibility');
});

it('links the experimental QTML example to the contract and the runnable experiment', () => {
  render(<Home />);
  const section = screen.getByRole('region', { name: 'Which record did the test open?' });
  expect(section.id).toBe('qtml');
  expect(section.textContent).toContain('Experimental integration');
  expect(Array.from(section.querySelectorAll('a'), link => link.href)).toEqual([
    'https://github.com/Quality-Max/qtml',
    'https://github.com/Quality-Max/qtml/tree/master/examples/9lives',
    'https://github.com/Quality-Max/9lives-runner/blob/main/docs/prove.md#wrong-target-fixture-experiment',
  ]);
});

it('links the hosted workflow to setup and an execution comparison', () => {
  render(<Home />);
  expect(screen.getByRole('link', { name: /Need shared runs/ }).getAttribute('href')).toBe('#cloud');
  expect(screen.getByRole('link', { name: /Start with QualityMax Cloud/ }).getAttribute('href')).toBe('https://docs.qualitymax.io/qualitymax-cloud/');
  expect(screen.getByRole('link', { name: /runnable checkout example/ }).getAttribute('href')).toBe('https://github.com/Quality-Max/qualitymax/tree/main/examples/checkout');
  expect(screen.getByRole('link', { name: /Inspect a saved Cloud run/ }).getAttribute('href')).toBe('https://docs.qualitymax.io/execution/#inspect-a-saved-run-with-mcp');
  expect(screen.getByRole('link', { name: /Compare local and hosted runs/ }).getAttribute('href')).toBe('https://docs.9lives.run/docs/qualitymax-cloud');
});
