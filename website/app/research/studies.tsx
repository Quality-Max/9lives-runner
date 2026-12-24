import { JsonLd, origin, project, publisher } from '../discovery';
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
  description: '9lives verified 97 of 100 Android journeys on one React Native app. Appium with WebdriverIO verified 100. See what changed in a separate 9lives run.',
};

export const visibility = {
  path: '/research/android-visibility',
  label: '05 / React Native · Android 15',
  title: 'What did one fewer Android lookup save?',
  description: 'Both tools completed 100 journeys. 9lives finished sooner in every pair. We also tested what happens when the SDK checks visibility in a single read.',
};

export const androidGpu = {
  path: '/research/android-gpu',
  label: '06 / Android 15 · Apple M2 Pro',
  title: 'Android GPU and reset benchmarks against Appium',
  description: '9lives took 22.8% less time across 98 matched pairs of Android sessions. Host rendering helped both drivers, and the first reset still cost 9lives time.',
  image: '/research/index.png',
  date: '2026-12-18',
};

export const cedar = {
  path: '/research/cedar-v2',
  label: '07 / Cedar v2 · Local web tests',
  title: '9lives vs e2e.com on 100 hidden bugs',
  description: 'In QualityMax’s Cedar v2 benchmark, two Codex sessions wrote browser tests for five apps. The 9lives suite caught 97/100 bugs and the e2e.com suite caught 96/100. Both missed the same three.',
  image: '/research/index.png',
  date: '2026-12-24',
};

type StudyMetadata = Pick<typeof timings, 'path' | 'title' | 'description'> & {image?: string};

export function researchMetadata({ path, title, description, image }: StudyMetadata): Metadata {
  const index = path === '/research';
  image ??= (index ? '/research/index' : path) + '.png';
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

export function Study({ study, children }: { study: typeof timings & { image?: string; date?: string }, children: React.ReactNode }) {
  const studies = [timings, transfer, nativeTS, stability, visibility, androidGpu, cedar];
  const next = studies[(studies.findIndex(item => item.path === study.path) + 1) % studies.length];
  const date = study.date ?? ([nativeTS.path, stability.path, visibility.path].includes(study.path) ? '2026-12-15' : '2026-12-14');
  return <article className="study">
    <JsonLd data={{ '@type': 'TechArticle', headline: study.title, description: study.description,
      url: origin + study.path, image: origin + (study.image ?? study.path + '.png'), author: publisher,
      publisher, datePublished: date, about: project }} />
    <a className="back" href="/research">← 9lives Research</a>
    <header>
      <p className="eyebrow">{study.label} · <time dateTime={date}>{date.slice(-2)} Dec 2026</time></p>
      <h1>{study.title}</h1>
      <p className="intro">{study.description}</p>
    </header>
    {children}
    <aside><p className="eyebrow">Another case study</p><a href={next.path}>{next.title} →</a></aside>
  </article>;
}
