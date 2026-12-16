import type { Metadata } from 'next';

export const timings = {
  path: '/research/flutter-driver-timings',
  label: '01 / Flutter · Prototype',
  title: 'The 30 seconds that almost disappeared',
  description: 'Our native prototype finished an Android activation flow 30.8 seconds ahead of Appium. When we timed the whole command, the gap shrank to 2.4 seconds.',
};
export const transfer = {
  path: '/research/transfer-defect',
  label: '02 / Transfer demo · v0.10.0',
  title: 'Did the test actually catch the bug?',
  description: 'We broke a $5 receipt on purpose. On Android, all three tests against the broken build failed. Only one reached the assertion that exposed the wrong amount.',
};

export const nativeTS = {
  path: '/research/react-native-typescript',
  label: '03 / React Native · Android',
  title: '9lives vs Appium + WebdriverIO',
  description: 'We wrote the same two journeys in TypeScript and ran them on one React Native app. See how the timings change when you count emulator startup.',
};

export const stability = {
  path: '/research/android-stability',
  label: '04 / React Native · Android 15',
  title: '100 journeys per tool on Android',
  description: 'We compared 9lives with Appium and WebdriverIO on the same React Native app. 9lives verified 97 of 100 journeys. Appium verified all 100. Then we tested a revised 9lives driver on its own.',
};

export const visibility = {
  path: '/research/android-visibility',
  label: '05 / React Native · Android 15',
  title: 'What did one fewer Android lookup save?',
  description: 'Both tools completed 100 journeys. 9lives finished sooner in every pair. We also tested what happens when the SDK checks visibility in a single read.',
};

export function researchMetadata({ path, title, description }: Pick<typeof timings, 'path' | 'title' | 'description'>): Metadata {
  const index = path === '/research';
  const image = (index ? '/research/index' : path) + '.png';
  const heading = index ? '9lives Research by QualityMax' : title + ' | 9lives Research';
  return {
    title: heading, description, alternates: { canonical: path },
    openGraph: {
      title: heading, description, url: path, siteName: '9lives Research',
      type: index ? 'website' : 'article', images: [{ url: image, width: 1200, height: 630, alt: title }],
    },
    twitter: { card: 'summary_large_image', title: heading, description, images: [image] },
  };
}

export function Study({ study, children }: { study: typeof timings, children: React.ReactNode }) {
  const studies = [timings, transfer, nativeTS, stability, visibility];
  const next = studies[(studies.findIndex(item => item.path === study.path) + 1) % studies.length];
  return <article className="study">
    <a className="back" href="/research">← 9lives Research</a>
    <header>
      <p className="eyebrow">{study.label} · {[nativeTS.path, stability.path, visibility.path].includes(study.path) ? <time dateTime="2026-12-15">15 Dec 2026</time> : <time dateTime="2026-12-14">14 Dec 2026</time>}</p>
      <h1>{study.title}</h1>
      <p className="intro">{study.description}</p>
    </header>
    {children}
    <aside><p className="eyebrow">Another case study</p><a href={next.path}>{next.title} →</a></aside>
  </article>;
}
