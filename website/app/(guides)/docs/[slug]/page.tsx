import { notFound } from 'next/navigation';
import { docs, pages } from '../../../../.docs/content.json';
import { Frame, docMeta } from '../frame';
import { CodeControls } from '../controls';

type Params = { params: Promise<{ slug: string }> };
export const dynamicParams = false;
export function generateStaticParams() {
  return docs.map(({ slug }) => ({ slug }));
}

async function guide(params: Params['params']) {
  const { slug } = await params;
  const path = '/docs/' + slug;
  if (!Object.hasOwn(pages, path)) notFound();
  return pages[path as keyof typeof pages];
}

// Keep descriptive Markdown headings in the article and use concise search titles.
const searchTitles: Record<string, string> = {
  quickstart: 'Run your first Playwright spec',
  transfer: 'Test a transfer on web, Android and iOS',
  'first-run': 'Catch a checkout bug with Playwright',
  confirm: 'Verify a fix across two Git revisions',
  verify: 'Verify HTTP postconditions independently',
  'test-assessment': 'Assess Playwright test coverage',
  mcp: 'MCP server for coding agents',
  cli: 'CLI command reference',
  compatibility: 'Playwright and mobile driver compatibility',
  'ios-driver': 'Appium setup for iOS Simulator',
  'android-driver': 'Appium and UiAutomator2 for Android',
};

export async function generateMetadata({ params }: Params) {
  const doc = await guide(params);
  return docMeta(doc.path, (searchTitles[doc.slug] ?? doc.title) + ' | 9lives Docs');
}

export default async function Article({ params }: Params) {
  const doc = await guide(params);
  return <Frame path={doc.path} title={doc.title} slug={doc.slug} sections={doc.sections}>
    {/* Only repository Markdown compiled with raw HTML disabled in scripts/docs.mjs. */}
    <div id={doc.ids[0]} className="docs-prose" dangerouslySetInnerHTML={{ __html: doc.html }} />
    <CodeControls />
  </Frame>;
}
