import { origin, docsUrl } from '../origins.mjs';

export { origin, docsUrl };
export const docsHome = docsUrl('/docs');
export const repository = 'https://github.com/Quality-Max/9lives-runner';
export const publisher = {
  '@type': 'Organization', '@id': 'https://qualitymax.io/#organization',
  name: 'QualityMax', url: 'https://qualitymax.io/',
};
export const project = {
  '@type': 'SoftwareSourceCode', '@id': origin + '/#project',
  name: '9lives', author: publisher,
  description: 'Open-source Playwright E2E testing for coding agents. Run one TypeScript test on web, Android and iOS through the CLI or MCP. Mobile is experimental.',
  codeRepository: repository,
  programmingLanguage: ['Go', 'TypeScript'], license: repository + '/blob/main/LICENSE',
  url: origin + '/',
};

export function JsonLd({ data }: { data: Record<string, unknown> }) {
  const json = JSON.stringify({ '@context': 'https://schema.org', ...data }).replace(/</g, '\\u003c');
  return <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: json }} />;
}

export function HomeData() {
  return <JsonLd data={{ '@graph': [
    { '@type': 'WebSite', name: '9lives', alternateName: '9lives by QualityMax',
      url: origin + '/', publisher, about: project },
    { '@type': 'VideoObject', name: 'Check a simulated $5 transfer with 9lives',
      description: 'One TypeScript test checks the displayed receipt in Chromium, on an Android emulator and in iOS Simulator before and after a deliberate defect.',
      thumbnailUrl: origin + '/transfer/native.webp', contentUrl: origin + '/transfer/native.mp4',
      // First production deployment of native.mp4 (GitHub deployment 8543119801).
      uploadDate: '2026-12-14T17:26:16Z', duration: 'PT28S', publisher },
  ] }} />;
}
